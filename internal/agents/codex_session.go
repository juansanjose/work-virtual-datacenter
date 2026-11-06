package agents

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type ReviewThread struct {
	TaskID    string `json:"task_id"`
	SessionID string `json:"session_id"`
}

func nativeReviewTurn(home, session string) (string, error) {
	if !ValidID(session) {
		return "", fmt.Errorf("native session identity missing")
	}
	files, err := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "*-"+session+".jsonl"))
	if err != nil {
		return "", err
	}
	if len(files) != 1 {
		return "", fmt.Errorf("exact native rollout missing")
	}
	f, err := os.Open(files[0])
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if info.Size() > 64<<20 {
		return "", fmt.Errorf("native rollout exceeds limit")
	}
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 4096), 4<<20)
	turn := ""
	for scan.Scan() {
		var event struct {
			Type    string `json:"type"`
			Payload struct {
				TurnID string `json:"turn_id"`
			} `json:"payload"`
		}
		if err = json.Unmarshal(scan.Bytes(), &event); err != nil {
			return "", err
		}
		if event.Type == "turn_context" && ValidID(event.Payload.TurnID) {
			turn = event.Payload.TurnID
		}
	}
	if err = scan.Err(); err != nil {
		return "", err
	}
	if turn == "" {
		return "", fmt.Errorf("actual native turn identity missing")
	}
	return turn, nil
}

func (s *Store) reviewThread(task string) (ReviewThread, error) {
	var thread ReviewThread
	if err := s.Get("review_threads", task, &thread); err == nil {
		return thread, nil
	} else if err != ErrNotFound {
		return thread, err
	}
	// Upgrade existing PRs by retaining their latest actual native thread.
	rows, err := s.List("agents")
	if err != nil {
		return thread, err
	}
	var latest Agent
	var candidate Task
	if err = s.Get("tasks", task, &candidate); err != nil && err != ErrNotFound {
		return thread, err
	}
	for _, row := range rows {
		var a Agent
		if err = json.Unmarshal(row, &a); err != nil {
			return thread, err
		}
		samePR := a.RootTask == task
		if !samePR && candidate.PRURL != "" && a.Runtime == "codex" && a.RootTask != "" {
			var prior Task
			if e := s.Get("tasks", a.RootTask, &prior); e == nil {
				samePR = prior.Repository == candidate.Repository && prior.PRURL == candidate.PRURL
			} else if e != ErrNotFound {
				return thread, e
			}
		}
		if samePR && a.Runtime == "codex" && a.Team == "supervisor" && a.SessionID != "" && (latest.SessionID == "" || a.Heartbeat.After(latest.Heartbeat)) {
			latest = a
		}
	}
	if latest.SessionID == "" {
		return thread, ErrNotFound
	}
	thread = ReviewThread{TaskID: task, SessionID: latest.SessionID}
	if err = s.bindReviewThread(task, thread.SessionID); err != nil {
		return thread, err
	}
	return thread, nil
}

func (s *Store) bindReviewThread(task, session string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old ReviewThread
	if err = get(tx, "review_threads", task, &old); err == nil {
		if old.SessionID == session {
			return nil
		}
		return fmt.Errorf("%w: PR already has a native Codex thread", ErrConflict)
	} else if err != ErrNotFound {
		return err
	}
	if err = put(tx, "review-thread:"+task, "review_threads", task, "native-codex", ReviewThread{TaskID: task, SessionID: session}); err != nil {
		return err
	}
	return tx.Commit()
}

// Read the engine's cumulative totals, including resumed turns, rather than
// adding terminal event counts from separate invocations of the same session.
func recordCodexSessionUsage(s *Store, home string, agent Agent) error {
	if !ValidID(agent.SessionID) {
		return fmt.Errorf("native session identity missing")
	}
	files, err := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "*-"+agent.SessionID+".jsonl"))
	if err != nil {
		return err
	}
	if len(files) != 1 {
		return fmt.Errorf("exact native Codex rollout is unavailable")
	}
	f, err := os.Open(files[0])
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() > 64<<20 {
		return fmt.Errorf("native rollout exceeds accounting limit")
	}
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 4096), 4<<20)
	var total struct {
		Input  int64 `json:"input_tokens"`
		Output int64 `json:"output_tokens"`
		Cached int64 `json:"cached_input_tokens"`
	}
	known := false
	day := ""
	for scan.Scan() {
		var e struct {
			Timestamp time.Time `json:"timestamp"`
			Type      string    `json:"type"`
			Payload   struct {
				Type string `json:"type"`
				Info struct {
					Total json.RawMessage `json:"total_token_usage"`
				} `json:"info"`
			} `json:"payload"`
		}
		if err = json.Unmarshal(scan.Bytes(), &e); err != nil {
			return err
		}
		if day == "" && !e.Timestamp.IsZero() {
			day = e.Timestamp.UTC().Format("2006-01-02")
		}
		if e.Type == "event_msg" && e.Payload.Type == "token_count" && len(e.Payload.Info.Total) > 0 && string(e.Payload.Info.Total) != "null" {
			if err = json.Unmarshal(e.Payload.Info.Total, &total); err != nil {
				return err
			}
			known = true
		}
	}
	if err = scan.Err(); err != nil {
		return err
	}
	if !known || day == "" {
		return fmt.Errorf("cumulative native usage missing")
	}
	u := Usage{ID: usageKey("codex", agent.SessionID), AgentID: agent.ID, SessionID: agent.SessionID, Team: agent.Team, Model: agent.Model, Billing: "account", Input: total.Input, Output: total.Output, CacheRead: total.Cached, CostKind: "unavailable", Day: day, Observed: time.Now().UTC()}
	rows, err := s.List("usage")
	if err != nil {
		return err
	}
	for _, row := range rows {
		var old Usage
		if err = json.Unmarshal(row, &old); err != nil {
			return err
		}
		if old.Billing == "account" && old.SessionID == u.SessionID && old.Day == u.Day {
			if old.Model != u.Model || old.Team != u.Team {
				return fmt.Errorf("native session attribution changed")
			}
			u.ID, u.AgentID = old.ID, old.AgentID
			break
		}
	}
	return s.RecordUsage(NewID(), u)
}
