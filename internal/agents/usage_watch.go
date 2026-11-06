package agents

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"
)

// observeHermesUsage reads the pinned engine's cumulative ledger. The transcript
// supplies the final snapshot under the same identity, avoiding a second charge.
func observeHermesUsage(s *Store, profile string, t Task, agent Agent, price TokenPrice, since time.Time) (float64, error) {
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(profile, "state.db")+"?mode=ro&_query_only=1&_busy_timeout=1000")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT id,started_at,COALESCE(input_tokens,0),COALESCE(output_tokens,0),COALESCE(cache_read_tokens,0),COALESCE(cache_write_tokens,0) FROM sessions WHERE started_at>=?`, float64(since.UnixMilli())/1000)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var started float64
		var input, output, read, write int64
		if err = rows.Scan(&id, &started, &input, &output, &read, &write); err != nil {
			return 0, err
		}
		if input < 0 || output < 0 || read < 0 || write < 0 {
			return 0, fmt.Errorf("invalid engine ledger counts")
		}
		if err = s.bindRuntimeSession(agent, id); err != nil {
			return 0, err
		}
		cost := float64(input+write)*price.Input + float64(read)*price.CacheRead + float64(output)*price.Output
		u := Usage{ID: usageKey(agent.ID, id), AgentID: agent.ID, SessionID: id, Team: agent.Team, Model: agent.Model, Billing: "metered", Input: input + read + write, Output: output, CacheRead: read, CostUSD: &cost, CostKind: "estimated", Day: time.UnixMilli(int64(started * 1000)).UTC().Format("2006-01-02"), Observed: time.Now().UTC()}
		if err = s.RecordUsage(NewID(), u); err != nil {
			return 0, err
		}
	}
	if err = rows.Err(); err != nil {
		return 0, err
	}
	var spent float64
	usage, err := s.List("usage")
	if err != nil {
		return 0, err
	}
	for _, raw := range usage {
		var u Usage
		if err = json.Unmarshal(raw, &u); err != nil {
			return 0, err
		}
		var a Agent
		if err = s.Get("agents", u.AgentID, &a); err != nil {
			return 0, err
		}
		if a.RootTask == t.ID && u.CostUSD != nil {
			spent += *u.CostUSD
		}
	}
	return spent, nil
}

func watchHermesUsage(ctx context.Context, s *Store, profile string, t Task, agent Agent, price TokenPrice, since time.Time, stop func()) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			spent, err := observeHermesUsage(s, profile, t, agent, price, since)
			if err != nil {
				observe(s, "usage-"+agent.ID, "hermes-ledger", "unknown", err.Error(), time.Now())
				continue
			}
			observe(s, "usage-"+agent.ID, "hermes-ledger", "healthy", "cumulative usage reconciled", time.Now())
			budget, err := s.Budget(time.Now().UTC().Format("2006-01-02"))
			if err != nil {
				stop()
				return
			}
			category := budget.Categories[usageCategory(agent.Model, agent.Team)]
			if spent >= t.EstimateUSD || budget.SpentUSD >= budget.LimitUSD || category.SpentUSD >= category.LimitUSD {
				_, _ = s.Message(Message{ID: "budget-stop-" + t.RuntimeKey(), Team: t.Team, TaskID: t.ID, Author: "usage-enforcer", Text: "Recorded usage reached the task allowance or daily ceiling; stopped this execution.", Created: time.Now().UTC()})
				stop()
				return
			}
		}
	}
}
