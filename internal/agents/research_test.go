package agents

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func researchFixture(t *testing.T, allow bool) (*Store, Task, ExecutorConfig) {
	t.Helper()
	root := t.TempDir()
	s, err := Open(filepath.Join(root, "state", "agents.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	job := task("research-parent", "go")
	job.AllowResearch = allow
	approve(t, s, job)
	job, err = s.Admit(job.ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Transition(job.ID, "running", "", "test"); err != nil {
		t.Fatal(err)
	}
	if err = s.Get("tasks", job.ID, &job); err != nil {
		t.Fatal(err)
	}
	parent := Agent{ID: job.AgentID, RootTask: job.ID, Team: job.Team, Runtime: "hermes", Model: "deepseek/deepseek-v4.1-flash-1017", Machine: "r640", Status: "running", TerminalID: "t-parent"}
	if err = s.Put("parent", "agents", parent.ID, "test", parent); err != nil {
		t.Fatal(err)
	}
	return s, job, ExecutorConfig{StateDir: root}
}

func TestResearchPermissionAndCapacityAreBoundToApproval(t *testing.T) {
	s, job, _ := researchFixture(t, false)
	changed := job
	changed.AllowResearch = true
	if changed.Digest() == job.Digest() {
		t.Fatal("research permission was not bound to approval")
	}
	if _, err := s.createResearch(job, "source-question", "question", []string{"file.go"}, "captured input"); err == nil {
		t.Fatal("unapproved child registered")
	}
	s2, parent, _ := researchFixture(t, true)
	other := task("other-team", "compute")
	approve(t, s2, other)
	if _, err := s2.Admit(other.ID, time.Now()); !errors.Is(err, ErrConflict) {
		t.Fatalf("parent did not reserve the child slot: %v", err)
	}
	first, err := s2.createResearch(parent, "source-question", "question", []string{"file.go"}, "captured input")
	if err != nil {
		t.Fatal(err)
	}
	var child Agent
	budget, err := s2.Budget(time.Now().UTC().Format("2006-01-02"))
	if err != nil || budget.Categories["research"].ReservedUSD != researchAllowanceUSD || budget.ReservedUSD != parent.EstimateUSD {
		t.Fatalf("child did not reserve within the shared task allowance: %+v %v", budget, err)
	}
	if err = s2.Get("agents", first.ID, &child); err != nil {
		t.Fatal(err)
	}
	if child.ParentID != parent.AgentID || child.RootTask != parent.ID || child.Model != researchModel || child.Status != "registered" || child.SessionID != "" {
		t.Fatalf("child not registered truthfully before inference: %+v", child)
	}
	again, err := s2.createResearch(parent, "source-question", "question", []string{"file.go"}, "later source content")
	if err != nil || again.InputDigest != first.InputDigest || again.Prompt != first.Prompt {
		t.Fatalf("retry replaced the captured source: %+v %v", again, err)
	}
	if _, err = s2.createResearch(parent, "source-question", "changed question", []string{"file.go"}, "changed"); !errors.Is(err, ErrConflict) {
		t.Fatalf("child request intent overwritten: %v", err)
	}
	if _, err = s2.createResearch(parent, "another-question", "question", []string{"file.go"}, "captured"); err == nil {
		t.Fatal("second simultaneous child admitted")
	}
}

func TestResearchCategoryExhaustionRefusesChildBeforeRegistration(t *testing.T) {
	s, parent, _ := researchFixture(t, true)
	a := Agent{ID: "prior-research", Team: "go", Runtime: "hermes", Model: researchModel, Status: "completed"}
	if err := s.Put("prior", "agents", a.ID, "test", a); err != nil {
		t.Fatal(err)
	}
	cost := .45
	u := Usage{ID: "prior-research-usage", AgentID: a.ID, SessionID: "prior-session", Team: a.Team, Model: a.Model, Billing: "metered", CostUSD: &cost, CostKind: "estimated", Day: time.Now().UTC().Format("2006-01-02")}
	if err := s.RecordUsage("prior-usage", u); err != nil {
		t.Fatal(err)
	}
	if _, err := s.createResearch(parent, "no-budget", "question", []string{"file.go"}, "source"); err == nil {
		t.Fatal("research exhausted category admitted")
	}
	rows, err := s.List("delegations")
	if err != nil || len(rows) != 0 {
		t.Fatalf("refused child was registered: %d %v", len(rows), err)
	}
}

func TestScopedWorkerMessagesCannotApproveOrChangeIdentity(t *testing.T) {
	s, job, cfg := researchFixture(t, false)
	dir := filepath.Join(cfg.StateDir, "worker-capabilities")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cap := WorkerCapability{ID: job.AgentID, Token: "test-capability", TaskID: job.ID, Digest: job.Digest()}
	data, _ := json.Marshal(cap)
	if err := os.WriteFile(filepath.Join(dir, job.AgentID+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	call := func(tool string, extra map[string]any) int {
		body := map[string]any{"worker_id": job.AgentID, "tool": tool}
		for k, v := range extra {
			body[k] = v
		}
		data, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "/worker", bytes.NewReader(data))
		req.Header.Set("Authorization", "Bearer test-capability")
		response := httptest.NewRecorder()
		serveWorkerTool(req.Context(), s, cfg, response, req)
		return response.Code
	}
	if code := call("send_message", map[string]any{"id": "reply-1", "text": "Implementation progress"}); code != 200 {
		t.Fatalf("scoped message failed: %d", code)
	}
	if code := call("send_message", map[string]any{"id": "reply-1", "text": "Implementation progress"}); code != 200 {
		t.Fatalf("message retry failed: %d", code)
	}
	rows, err := s.List("messages")
	if err != nil || len(rows) != 1 {
		t.Fatalf("duplicate worker message: %d %v", len(rows), err)
	}
	var message Message
	if err = json.Unmarshal(rows[0], &message); err != nil {
		t.Fatal(err)
	}
	if message.Author != job.AgentID || message.TaskID != job.ID || message.Team != job.Team {
		t.Fatalf("worker message identity not derived: %+v", message)
	}
	if code := call("approve", map[string]any{}); code != 400 {
		t.Fatalf("approval tool exposed: %d", code)
	}
	if code := call("send_message", map[string]any{"id": "forged", "text": "x", "team": "networking"}); code != 400 {
		t.Fatalf("worker changed team identity: %d", code)
	}
	if code := call("delegate_research", map[string]any{"id": "child", "question": "x", "paths": []string{"file.go"}}); code != 400 {
		t.Fatalf("unapproved research accepted: %d", code)
	}
}

func TestCoordinatorCannotClaimRemoteRuntimeIdentity(t *testing.T) {
	s := testStore(t)
	api := API{Store: s, Principals: []Principal{{Name: "console", Token: "key", Role: "coordinator"}}}
	req := httptest.NewRequest("POST", "/v1/agents", bytes.NewBufferString(`{"id":"engineer-go","team":"go","runtime":"hermes","model":"deepseek","machine":"r640"}`))
	req.Header.Set("Authorization", "Bearer key")
	response := httptest.NewRecorder()
	api.ServeHTTP(response, req)
	if response.Code != 403 {
		t.Fatalf("coordinator forged remote identity: %d %s", response.Code, response.Body.String())
	}
}
