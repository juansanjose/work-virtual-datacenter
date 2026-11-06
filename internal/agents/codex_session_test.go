package agents

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestReviewThreadAPIUsesTaskIdentity(t *testing.T) {
	a := statusAPI(t)
	job := task("thread-api", "go")
	if err := a.Store.CreateTask(job, "operator"); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.bindReviewThread(job.ID, "actual-native-thread"); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/v1/review_threads/"+job.ID, nil)
	r.Header.Set("Authorization", "Bearer console-secret")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("thread unavailable by task identity: %d %s", w.Code, w.Body)
	}
	var result map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result["id"] != job.ID || result["session_id"] != "actual-native-thread" || result["team"] != "go" {
		t.Fatalf("wrong thread projection: %+v", result)
	}
}

func TestResumedReviewAccountsOneCumulativeNativeSession(t *testing.T) {
	s := testStore(t)
	home := t.TempDir()
	sid := "01a1b24c-3b46-7451-a026-05b2b7649cc5"
	dir := filepath.Join(home, "sessions", "2026", "11", "06")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "rollout-2026-11-06T19-18-23-"+sid+".jsonl")
	write := func(input int) {
		b, _ := json.Marshal(map[string]any{"timestamp": "2026-11-06T19:18:23Z", "type": "event_msg", "payload": map[string]any{"type": "token_count", "info": map[string]any{"total_token_usage": map[string]int{"input_tokens": input, "output_tokens": 5, "cached_input_tokens": 10}}}})
		context, _ := json.Marshal(map[string]any{"type": "turn_context", "payload": map[string]string{"turn_id": "turn-" + strconv.Itoa(input)}})
		if err := os.WriteFile(file, append(append(append(context, '\n'), b...), '\n'), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a := Agent{ID: "review-head-one", RootTask: "pr-task", Team: "supervisor", Runtime: "codex", Model: "gpt-6.1-sol", SessionID: sid}
	if err := s.Put("agent-one", "agents", a.ID, "test", a); err != nil {
		t.Fatal(err)
	}
	if err := s.bindReviewThread(a.RootTask, sid); err != nil {
		t.Fatal(err)
	}
	if err := s.bindReviewThread(a.RootTask, "different-session"); err == nil {
		t.Fatal("PR silently switched native thread")
	}
	write(100)
	if err := recordCodexSessionUsage(s, home, a); err != nil {
		t.Fatal(err)
	}
	a.ID = "review-head-two"
	if err := s.Put("agent-two", "agents", a.ID, "test", a); err != nil {
		t.Fatal(err)
	}
	write(250)
	turn, err := nativeReviewTurn(home, sid)
	if err != nil || turn != "turn-250" {
		t.Fatalf("latest resumed turn lost: %q %v", turn, err)
	}
	for range 2 {
		if err := recordCodexSessionUsage(s, home, a); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.List("usage")
	if err != nil || len(rows) != 1 {
		t.Fatalf("duplicated resumed session: %d %v", len(rows), err)
	}
	var u Usage
	if err = json.Unmarshal(rows[0], &u); err != nil {
		t.Fatal(err)
	}
	if u.Input != 250 || u.AgentID != "review-head-one" || u.CostUSD != nil || u.Billing != "account" {
		t.Fatalf("wrong cumulative attribution: %+v", u)
	}
	budget, err := s.Budget("2026-11-06")
	if err != nil {
		t.Fatal(err)
	}
	if budget.SpentUSD != 0 || budget.AccountTokens != 255 {
		t.Fatalf("account usage double-counted or metered: %+v", budget)
	}
}
