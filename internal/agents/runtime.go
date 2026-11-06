package agents

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type RuntimeEvent struct {
	SessionID                string
	Text                     string
	Terminal                 bool
	Failed                   bool
	Input, Output, CacheRead int64
	CostUSD                  *float64
	UsageKnown               bool
}

type TokenPrice struct {
	Input     float64 `json:"input"`
	Output    float64 `json:"output"`
	CacheRead float64 `json:"cache_read"`
}

// ProgramStatus speaks Herdr Core's OSC 7501 key/value protocol, not the older TUI API.
func ProgramStatus(out io.Writer, state, app string) {
	switch state {
	case "idle", "working", "done", "blocked", "error":
	default:
		return
	}
	if !identifier.MatchString(app) {
		return
	}
	fmt.Fprintf(out, "\x1b]7501;state=%s:app=%s\x1b\\", state, app)
}

// DecodeRuntimeEvent consumes engine JSON, never terminal-screen heuristics.
func DecodeRuntimeEvent(runtime string, line []byte) (RuntimeEvent, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(line, &m); err != nil {
		return RuntimeEvent{}, err
	}
	var typ string
	_ = json.Unmarshal(m["type"], &typ)
	var e RuntimeEvent
	if runtime == "hermes" {
		_ = json.Unmarshal(m["session_id"], &e.SessionID)
		switch typ {
		case "text":
			_ = json.Unmarshal(m["text"], &e.Text)
		case "result":
			e.Terminal = true
			var code int
			if err := json.Unmarshal(m["exit_code"], &code); err != nil {
				return e, fmt.Errorf("Hermes result missing exit_code")
			}
			e.Failed = code != 0
			_ = json.Unmarshal(m["text"], &e.Text)
			var tokens struct {
				Input      int64 `json:"input"`
				Output     int64 `json:"output"`
				CacheRead  int64 `json:"cache_read"`
				CacheWrite int64 `json:"cache_write"`
			}
			if err := json.Unmarshal(m["tokens"], &tokens); err == nil {
				e.UsageKnown = true
				// Hermes CanonicalUsage stores uncached input separately from cache tokens.
				e.Input = tokens.Input + tokens.CacheRead + tokens.CacheWrite
				e.Output = tokens.Output
				e.CacheRead = tokens.CacheRead
			}
			if b := m["cost_usd"]; len(b) > 0 && string(b) != "null" {
				var cost float64
				if err := json.Unmarshal(b, &cost); err != nil {
					return e, err
				}
				e.CostUSD = &cost
			}
		}
		return e, nil
	}
	if runtime != "codex" {
		return e, fmt.Errorf("unsupported runtime %q", runtime)
	}
	switch typ {
	case "thread.started":
		_ = json.Unmarshal(m["thread_id"], &e.SessionID)
	case "turn.completed":
		e.Terminal = true
		var u struct {
			Input  int64 `json:"input_tokens"`
			Output int64 `json:"output_tokens"`
			Cached int64 `json:"cached_input_tokens"`
		}
		if err := json.Unmarshal(m["usage"], &u); err != nil {
			return e, fmt.Errorf("invalid Codex usage: %w", err)
		}
		e.Input = u.Input
		e.UsageKnown = true
		e.Output = u.Output
		e.CacheRead = u.Cached
	case "turn.failed", "error":
		e.Terminal = typ == "turn.failed"
		e.Failed = true
		e.Text = string(m["error"])
	case "item.completed":
		var item struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(m["item"], &item); err == nil && item.Type == "agent_message" {
			e.Text = item.Text
		}
	}
	return e, nil
}

type Herdr struct{ Binary, Runner string }
type Terminal struct {
	ID       string          `json:"address"`
	Name     string          `json:"name"`
	ExitCode *int            `json:"exit_code"`
	Signal   *int            `json:"signal"`
	State    string          `json:"state"`
	Reason   string          `json:"reason"`
	Status   json.RawMessage `json:"status"`
	Parent   string          `json:"parent"`
}

func (h Herdr) command(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, h.Binary, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("Herdr %s: %w: %s", args[0], err, stderr.String())
	}
	return b, nil
}
func (h Herdr) Inspect(ctx context.Context, name string) (Terminal, error) {
	b, err := h.command(ctx, "get", "--json", name)
	if err != nil {
		return Terminal{}, err
	}
	var result struct {
		Terminal *Terminal `json:"terminal"`
	}
	var terminal Terminal
	if err = json.Unmarshal(b, &result); err != nil {
		return terminal, err
	}
	if result.Terminal != nil {
		terminal = *result.Terminal
	} else {
		if err = json.Unmarshal(b, &terminal); err != nil {
			return terminal, err
		}
	}
	if terminal.ID == "" {
		return terminal, fmt.Errorf("Herdr returned no terminal ID")
	}
	return terminal, nil
}

// Launch reconciles a complete inventory first. Failed observations never prove absence.
func (h Herdr) Launch(ctx context.Context, t Task) (Terminal, error) {
	name := "vdc-" + t.RuntimeKey()
	b, err := h.command(ctx, "ls", "--all", "--json")
	if err != nil {
		return Terminal{}, fmt.Errorf("runtime inventory unavailable: %w", err)
	}
	var inventory struct {
		Terminals []Terminal `json:"terminals"`
	}
	if err = json.Unmarshal(b, &inventory); err != nil {
		return Terminal{}, err
	}
	if inventory.Terminals == nil {
		return Terminal{}, fmt.Errorf("runtime inventory is incomplete")
	}
	for _, v := range inventory.Terminals {
		if v.Name == name {
			return h.Inspect(ctx, name)
		}
	}
	if !ValidID(t.ID) {
		return Terminal{}, fmt.Errorf("invalid task ID")
	}
	args := []string{"run", "--json", "--bg", "--outlive-parent", "--no-notify", "--name", name, "--label", "herdr.space=vdc-" + t.Team, "--label", "herdr.tab=" + t.ID, "--label", "vdc.agent=" + t.AgentID, "--label", "vdc.task=" + t.ID, "--", h.Runner, t.ID}
	if _, err := h.command(ctx, args...); err != nil {
		// A failed transport or concurrent name claim may still have started the job.
		if current, inspectErr := h.Inspect(ctx, name); inspectErr == nil {
			return current, nil
		}
		return Terminal{}, err
	}
	return h.Inspect(ctx, name)
}

// FollowRuntime writes exact engine events to the artifact log and persists session/usage.
// The caller enforces process isolation and a wall-clock limit before supplying the stream.
func FollowRuntime(s *Store, agent Agent, stream io.Reader, logPath string) error {
	return FollowRuntimePriced(s, agent, stream, logPath, TokenPrice{})
}

func FollowRuntimePriced(s *Store, agent Agent, stream io.Reader, logPath string, price TokenPrice) error {
	if err := os.MkdirAll(filepath.Dir(logPath), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(stream)
	scanner.Buffer(make([]byte, 4096), 4<<20)
	terminal := false
	failed := false
	for scanner.Scan() {
		line := scanner.Bytes()
		if _, err = f.Write(append(append([]byte{}, line...), '\n')); err != nil {
			return err
		}
		e, err := DecodeRuntimeEvent(agent.Runtime, line)
		if err != nil {
			return err
		}
		if e.SessionID != "" {
			agent.SessionID = e.SessionID
		}
		agent.Heartbeat = time.Now().UTC()
		agent.Status = "running"
		if e.Text != "" {
			agent.Activity = e.Text
			if len(agent.Activity) > 500 {
				agent.Activity = agent.Activity[:500]
			}
		}
		if e.Terminal {
			terminal = true
			failed = e.Failed
			agent.Status = "completed"
			if e.Failed {
				agent.Status = "failed"
			}
		}
		if err = s.Put(NewID(), "agents", agent.ID, "runtime", agent); err != nil {
			return err
		}
		if e.Terminal && agent.SessionID != "" {
			if e.CostUSD == nil && e.UsageKnown && price.Input > 0 && price.Output > 0 && price.CacheRead >= 0 {
				uncached := e.Input - e.CacheRead
				if uncached < 0 {
					return fmt.Errorf("cache token count exceeds total input")
				}
				cost := float64(uncached)*price.Input + float64(e.CacheRead)*price.CacheRead + float64(e.Output)*price.Output
				e.CostUSD = &cost
			}
			billing := "metered"
			if agent.Runtime == "codex" {
				billing = "account"
			}
			kind := "unavailable"
			if e.CostUSD != nil {
				kind = "estimated"
			}
			u := Usage{ID: usageKey(agent.ID, agent.SessionID), AgentID: agent.ID, SessionID: agent.SessionID, Team: agent.Team, Model: agent.Model, Billing: billing, Input: e.Input, Output: e.Output, CacheRead: e.CacheRead, CostUSD: e.CostUSD, CostKind: kind, Day: time.Now().UTC().Format("2006-01-02"), Observed: time.Now().UTC()}
			if len(u.ID) > 128 {
				u.ID = agent.ID + ":" + NewID()
			}
			if err = s.RecordUsage(NewID(), u); err != nil {
				return err
			}
		}
	}
	if err = scanner.Err(); err != nil {
		return err
	}
	if !terminal {
		return errors.New("runtime stream ended without a terminal result; outcome unknown")
	}
	if failed {
		return errors.New("runtime reported failure")
	}
	return nil
}
