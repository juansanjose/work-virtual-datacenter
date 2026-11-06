package agents

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHermesFinalAndReplayKeepSessionStartDay(t *testing.T) {
	start := time.Date(2026, 11, 6, 23, 59, 59, 0, time.UTC)
	finish := start.Add(2 * time.Second)
	for _, hasLedger := range []bool{false, true} {
		t.Run(fmt.Sprint(hasLedger), func(t *testing.T) {
			s := testStore(t)
			a := Agent{ID: "midnight-worker", Team: "go", Runtime: "hermes", Model: "deepseek"}
			if err := s.Put("register", "agents", a.ID, "test", a); err != nil {
				t.Fatal(err)
			}
			if hasLedger {
				cost := .001
				prior := Usage{ID: usageKey(a.ID, "midnight-session"), AgentID: a.ID, SessionID: "midnight-session", Team: a.Team, Model: a.Model, Billing: "metered", Input: 1, CostUSD: &cost, CostKind: "estimated", Day: start.Format("2006-01-02")}
				if err := s.RecordUsage("ledger", prior); err != nil {
					t.Fatal(err)
				}
			}
			stream := fmt.Sprintf("{\"type\":\"system\",\"subtype\":\"init\",\"timestamp\":%d}\n{\"type\":\"result\",\"timestamp\":%d,\"session_id\":\"midnight-session\",\"exit_code\":0,\"tokens\":{\"input\":2,\"output\":1,\"cache_read\":1}}\n", start.UnixMilli(), finish.UnixMilli())
			for range 2 {
				if err := FollowRuntimePriced(s, a, strings.NewReader(stream), filepath.Join(t.TempDir(), "runtime.jsonl"), TokenPrice{Input: .001, Output: .002, CacheRead: .0001}); err != nil {
					t.Fatal(err)
				}
			}
			rows, err := s.List("usage")
			if err != nil || len(rows) != 1 {
				t.Fatalf("midnight session duplicated: %d %v", len(rows), err)
			}
			var u Usage
			if err = json.Unmarshal(rows[0], &u); err != nil {
				t.Fatal(err)
			}
			if u.Day != start.Format("2006-01-02") || u.Input != 2 || u.Output != 1 {
				t.Fatalf("wrong final day or counts: %+v", u)
			}
		})
	}
}

func TestRuntimeAdaptersRequireTerminalResults(t *testing.T) {
	s := testStore(t)
	a := Agent{ID: "codex-review", Runtime: "codex", Team: "supervisor", Model: "gpt-6.1-sol"}
	if err := s.Put("register-review", "agents", a.ID, "scheduler", a); err != nil {
		t.Fatal(err)
	}
	if err := FollowRuntime(s, a, strings.NewReader("{\"type\":\"thread.started\",\"thread_id\":\"thread-one\"}\n"), filepath.Join(t.TempDir(), "partial.jsonl")); err == nil {
		t.Fatal("partial stream treated as success")
	}
	stream := `{"type":"thread.started","thread_id":"thread-one"}
{"type":"item.completed","item":{"type":"agent_message","text":"Findings recorded"}}
{"type":"turn.completed","usage":{"input_tokens":120,"output_tokens":30,"cached_input_tokens":20}}
`
	path := filepath.Join(t.TempDir(), "complete.jsonl")
	if err := FollowRuntime(s, a, strings.NewReader(stream), path); err != nil {
		t.Fatal(err)
	}
	var stored Agent
	if err := s.Get("agents", a.ID, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.SessionID != "thread-one" || stored.Status != "completed" {
		t.Fatalf("wrong runtime state %+v", stored)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "turn.completed") {
		t.Fatalf("missing transcript: %v", err)
	}
}

func TestHermesStructuredFailure(t *testing.T) {
	e, err := DecodeRuntimeEvent("hermes", []byte(`{"type":"result","session_id":"s1","exit_code":1,"tokens":{"input":10,"output":2},"text":"rate limited"}`))
	if err != nil || !e.Terminal || !e.Failed || e.Input != 10 {
		t.Fatalf("failure lost: %+v %v", e, err)
	}
	if _, err = DecodeRuntimeEvent("hermes", []byte(`{"type":"result"}`)); err == nil {
		t.Fatal("missing exit code accepted")
	}
}

func TestCoreTerminalAcceptsStructuredStatus(t *testing.T) {
	var terminal Terminal
	err := json.Unmarshal([]byte(`{"address":"t1m","name":"vdc-job","state":"live","status":{"app":"vdc-hermes","state":"working"},"exit_code":null}`), &terminal)
	if err != nil || terminal.ID != "t1m" || terminal.Name != "vdc-job" {
		t.Fatalf("native Core status failed: %+v %v", terminal, err)
	}
}

func TestHermesResultAlreadyContainsTotalInput(t *testing.T) {
	e, err := DecodeRuntimeEvent("hermes", []byte(`{"type":"result","exit_code":0,"session_id":"session","tokens":{"input":17,"output":2,"cache_read":10,"cache_write":4}}`))
	if err != nil || e.Input != 17 || e.CacheRead != 10 || e.Output != 2 {
		t.Fatalf("canonical cache usage miscounted: %+v %v", e, err)
	}
}

func TestRestoredShellDoesNotProveTheWorkerStillRuns(t *testing.T) {
	shell := Terminal{Foreground: &TerminalForeground{Argv: []string{"/bin/bash", "--login"}}}
	if terminalHasDriver(shell, "execute", "--task", "task") {
		t.Fatal("restored shell accepted as worker")
	}
	scope := Terminal{Foreground: &TerminalForeground{Argv: []string{"systemd-run", "--scope", "/usr/local/bin/vdc-agent-control", "agents", "execute", "--config", "/etc/vdc-agents/executor.json", "--task", "task"}}}
	if !terminalHasDriver(scope, "execute", "--task", "task") {
		t.Fatal("fixed scoped driver not recognized")
	}
	if terminalHasDriver(scope, "execute", "--task", "other-task") {
		t.Fatal("wrong task accepted as runtime proof")
	}
}

func TestConcurrentRuntimeMetadataPreservesCompletion(t *testing.T) {
	s := testStore(t)
	stale := Agent{ID: "fast-worker", RootTask: "task", Runtime: "hermes", Model: "deepseek", Status: "registered"}
	if err := s.Put("register-fast", "agents", stale.ID, "scheduler", stale); err != nil {
		t.Fatal(err)
	}
	done := stale
	done.SessionID = "real-session"
	done.Status = "completed"
	done.Activity = "done"
	if err := s.recordRuntimeState(done); err != nil {
		t.Fatal(err)
	}
	if err := s.attachRuntime(stale.ID, "t-fast"); err != nil {
		t.Fatal(err)
	}
	if err := s.touchRuntime(stale.ID, "t-fast"); err != nil {
		t.Fatal(err)
	}
	// The follower still holds a snapshot from before launch attached the terminal.
	if err := s.recordRuntimeState(done); err != nil {
		t.Fatal(err)
	}
	partial := done
	partial.Status = "running"
	if err := s.recordRuntimeState(partial); err != nil {
		t.Fatal(err)
	}
	var got Agent
	if err := s.Get("agents", stale.ID, &got); err != nil {
		t.Fatal(err)
	}
	if got.TerminalID != "t-fast" || got.SessionID != "real-session" || got.Status != "completed" {
		t.Fatalf("concurrent updates lost state: %+v", got)
	}
}
