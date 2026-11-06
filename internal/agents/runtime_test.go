package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
