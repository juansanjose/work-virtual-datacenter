package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "agents.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func task(id, team string) Task {
	return Task{ID: id, Team: team, Title: "Add bounded helper", Prompt: "Implement the approved helper", Repository: "github.com/juansanjose/work-virtual-datacenter", BaseCommit: strings.Repeat("a", 40), SpecChange: "add-agent-control-plane", SpecRevision: strings.Repeat("b", 40), SpecTasks: []string{"2.1"}, Acceptance: []string{"Tests pass"}, AllowedPaths: []string{"internal/example/"}, EstimateUSD: 1}
}
func approve(t *testing.T, s *Store, job Task) {
	t.Helper()
	if err := s.CreateTask(job, "coordinator"); err != nil {
		t.Fatal(err)
	}
	if err := s.ApproveTask(job.ID, job.Digest(), "operator"); err != nil {
		t.Fatal(err)
	}
}

func TestApprovalBindsScope(t *testing.T) {
	s := testStore(t)
	job := task("scope", "go")
	if err := s.CreateTask(job, "planner"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Admit(job.ID, time.Now()); !errors.Is(err, ErrConflict) {
		t.Fatalf("unapproved task admitted: %v", err)
	}
	changed := job
	changed.Prompt = "Different work"
	if err := s.ApproveTask(job.ID, changed.Digest(), "operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale scope accepted: %v", err)
	}
	if err := s.CreateTask(changed, "planner"); !errors.Is(err, ErrConflict) {
		t.Fatalf("immutable task overwritten: %v", err)
	}
}

func TestConcurrentAdmissionAndDependencies(t *testing.T) {
	s := testStore(t)
	a := task("first", "go")
	b := task("second", "go")
	c := task("third", "networking")
	d := task("fourth", "compute")
	for _, job := range []Task{a, b, c, d} {
		approve(t, s, job)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	for _, id := range []string{a.ID, b.ID, c.ID, d.ID} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_, err := s.Admit(id, time.Now())
			if err == nil {
				mu.Lock()
				success++
				mu.Unlock()
			}
		}(id)
	}
	wg.Wait()
	if success != 2 {
		t.Fatalf("want two admitted, got %d", success)
	}
	x := task("dependent", "slurm")
	x.Dependencies = []string{"missing"}
	approve(t, s, x)
	if _, err := s.Admit(x.ID, time.Now()); !errors.Is(err, ErrConflict) {
		t.Fatalf("dependency bypassed: %v", err)
	}
}

func TestBudgetReservationAndUnknownCost(t *testing.T) {
	s := testStore(t)
	day := time.Now().UTC().Format("2006-01-02")
	agent := Agent{ID: "worker", Team: "go", Model: "deepseek", Runtime: "hermes"}
	if err := s.Put("register", "agents", agent.ID, "scheduler", agent); err != nil {
		t.Fatal(err)
	}
	cost := 4.25
	u := Usage{ID: "session-a", AgentID: agent.ID, SessionID: "session-a", Team: agent.Team, Model: agent.Model, Billing: "metered", Input: 100, CostUSD: &cost, CostKind: "estimated", Day: day}
	if err := s.RecordUsage("usage-1", u); err != nil {
		t.Fatal(err)
	}
	job := task("overbudget", "go")
	approve(t, s, job)
	if _, err := s.Admit(job.ID, time.Now()); !errors.Is(err, ErrConflict) {
		t.Fatalf("overspend accepted: %v", err)
	}
	u.CostUSD = nil
	u.CostKind = "unavailable"
	if err := s.RecordUsage("usage-2", u); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Admit(job.ID, time.Now()); !errors.Is(err, ErrConflict) {
		t.Fatalf("unknown usage accepted: %v", err)
	}
}

func TestImplementationCategoryCannotBorrowResearchOrReviewBudget(t *testing.T) {
	s := testStore(t)
	a := Agent{ID: "prior-implementation", Team: "go", Runtime: "hermes", Model: "deepseek", Status: "completed"}
	if err := s.Put("prior-impl", "agents", a.ID, "test", a); err != nil {
		t.Fatal(err)
	}
	cost := 2.8
	u := Usage{ID: "prior-impl-usage", AgentID: a.ID, SessionID: "prior-impl-session", Team: a.Team, Model: a.Model, Billing: "metered", CostUSD: &cost, CostKind: "estimated", Day: time.Now().UTC().Format("2006-01-02")}
	if err := s.RecordUsage("prior-impl-usage", u); err != nil {
		t.Fatal(err)
	}
	job := task("category-exhausted", "go")
	job.EstimateUSD = .3
	approve(t, s, job)
	if _, err := s.Admit(job.ID, time.Now()); !errors.Is(err, ErrConflict) {
		t.Fatalf("implementation borrowed another category: %v", err)
	}
	budget, err := s.Budget(u.Day)
	if err != nil {
		t.Fatal(err)
	}
	if budget.RemainingUSD < 2 || budget.Categories["implementation"].RemainingUSD > .201 {
		t.Fatalf("wrong category accounting: %+v", budget)
	}
}

func TestAdmissionWaitPreservesApprovalAndConcurrentCancellation(t *testing.T) {
	s := testStore(t)
	job := task("waiting", "go")
	approve(t, s, job)
	if err := s.AdmissionWait(job.ID, "dependency missing"); err != nil {
		t.Fatal(err)
	}
	var current Task
	if err := s.Get("tasks", job.ID, &current); err != nil {
		t.Fatal(err)
	}
	if current.Error != "dependency missing" || current.Digest() != job.Digest() || current.ApprovalDigest != job.Digest() || current.Status != "approved" {
		t.Fatalf("waiting changed intent: %+v", current)
	}
	if err := s.Transition(job.ID, "cancelled", "operator cancellation", "operator"); err != nil {
		t.Fatal(err)
	}
	if err := s.AdmissionWait(job.ID, "stale scheduler result"); err != nil {
		t.Fatal(err)
	}
	if err := s.Get("tasks", job.ID, &current); err != nil {
		t.Fatal(err)
	}
	if current.Status != "cancelled" || current.Error != "operator cancellation" {
		t.Fatal("late scheduler response overwrote cancellation")
	}
}

func TestExternalEffectsRecheckPauseAndTaskCancellation(t *testing.T) {
	s := testStore(t)
	job := task("effect-guard", "go")
	approve(t, s, job)
	if err := s.Get("tasks", job.ID, &job); err != nil {
		t.Fatal(err)
	}
	if err := s.taskEffectCurrent(job); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("pause-effects", "settings", "paused", "operator", true); err != nil {
		t.Fatal(err)
	}
	if err := s.taskEffectCurrent(job); err == nil {
		t.Fatal("paused effects allowed")
	}
	if err := s.Put("resume-effects", "settings", "paused", "operator", false); err != nil {
		t.Fatal(err)
	}
	if err := s.Transition(job.ID, "cancelled", "operator cancellation", "operator"); err != nil {
		t.Fatal(err)
	}
	if err := s.taskEffectCurrent(job); err == nil {
		t.Fatal("cancelled task's stale effect snapshot allowed")
	}
}

func TestUsageReplayAndRebuild(t *testing.T) {
	s := testStore(t)
	a := Agent{ID: "parent", Team: "go", Model: "worker"}
	child := Agent{ID: "child", ParentID: a.ID, Team: "go", Model: "worker"}
	for _, v := range []Agent{a, child} {
		if err := s.Put("register-"+v.ID, "agents", v.ID, "scheduler", v); err != nil {
			t.Fatal(err)
		}
	}
	day := time.Now().UTC().Format("2006-01-02")
	cost := .25
	for _, id := range []string{a.ID, child.ID} {
		u := Usage{ID: id, AgentID: id, SessionID: id, Team: "go", Model: "worker", Billing: "metered", Input: 20, Output: 10, Day: day, CostUSD: &cost, CostKind: "estimated"}
		for i := 0; i < 2; i++ {
			if err := s.RecordUsage("usage-"+id, u); err != nil {
				t.Fatal(err)
			}
		}
	}
	b, err := s.Budget(day)
	if err != nil || b.SpentUSD != .5 {
		t.Fatalf("double counted usage: %+v %v", b, err)
	}
	if err = s.Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	b, err = s.Budget(day)
	if err != nil || b.SpentUSD != .5 {
		t.Fatalf("rebuild lost usage: %+v %v", b, err)
	}
	if err = s.Put("register-parent", "agents", a.ID, "scheduler", child); !errors.Is(err, ErrConflict) {
		t.Fatalf("event payload collision accepted: %v", err)
	}
}

func TestAPIApprovalSeparationAndFreshness(t *testing.T) {
	s := testStore(t)
	now := time.Now().UTC()
	job := task("api-task", "go")
	if err := s.CreateTask(job, "planner"); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: s, Now: func() time.Time { return now }, Principals: []Principal{{Name: "console", Token: "console-secret", Role: "coordinator"}, {Name: "operator", Token: "operator-secret", Role: "operator"}, {Name: "worker", Token: "worker-secret", Role: "worker", AgentID: "w1"}}}
	for _, token := range []string{"console-secret", "worker-secret", ""} {
		r := httptest.NewRequest("POST", "/v1/tasks/api-task/approve", strings.NewReader(fmt.Sprintf(`{"digest":%q}`, job.Digest())))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden && w.Code != http.StatusUnauthorized {
			t.Fatalf("agent approved task: %d %s", w.Code, w.Body)
		}
	}
	stale := Agent{ID: "stale", Team: "go", Runtime: "hermes", Model: "deepseek", Status: "running", Heartbeat: now.Add(-2 * time.Minute)}
	if err := s.Put("stale-register", "agents", stale.ID, "scheduler", stale); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/v1/agents", nil)
	r.Header.Set("Authorization", "Bearer console-secret")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	var rows []Agent
	if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || !rows[0].Stale || rows[0].Status != "running" {
		t.Fatalf("stale outcome fabricated: %s", w.Body)
	}
}

func TestWorkerCannotImpersonateOtherAgent(t *testing.T) {
	s := testStore(t)
	api := API{Store: s, Principals: []Principal{{Name: "worker-one", Token: "key", Role: "worker", AgentID: "one"}}}
	for _, path := range []string{"/v1/agents/two/heartbeat", "/v1/tasks", "/v1/pause", "/v1/agents"} {
		r := httptest.NewRequest("POST", path, strings.NewReader(`{}`))
		r.Header.Set("Authorization", "Bearer key")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("unauthorized operation %s: %d", path, w.Code)
		}
	}
}

func TestMessagesReplayWithoutChangingAuthorship(t *testing.T) {
	s := testStore(t)
	m := Message{ID: "message-one", Team: "go", Text: "Please review", Author: "console", Created: time.Now()}
	first, err := s.Message(m)
	if err != nil {
		t.Fatal(err)
	}
	m.Created = time.Now().Add(time.Hour)
	again, err := s.Message(m)
	if err != nil || !again.Created.Equal(first.Created) {
		t.Fatalf("message retry changed timestamp: %+v %v", again, err)
	}
	m.Author = "operator"
	if _, err = s.Message(m); !errors.Is(err, ErrConflict) {
		t.Fatalf("message authorship changed: %v", err)
	}
}

func TestCorrectionAdmissionRetainsScopeAndReservesNoExtraAllowance(t *testing.T) {
	s := testStore(t)
	job := task("correction", "go")
	approve(t, s, job)
	first, err := s.Admit(job.ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"running", "review", "changes_requested"} {
		if err = s.Transition(job.ID, state, "", "test"); err != nil {
			t.Fatal(err)
		}
	}
	// Publication must merge only links and preserve a concurrent correction state.
	linked, err := s.SetTaskLinks(job.ID, "https://github.com/example/repo/issues/1", "")
	if err != nil || linked.Status != "changes_requested" {
		t.Fatalf("publication clobbered state: %+v %v", linked, err)
	}
	second, err := s.Admit(job.ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if second.Digest() != first.Digest() || second.ApprovalDigest != first.ApprovalDigest || second.Attempt != 2 || second.WorkflowID == first.WorkflowID || second.RuntimeKey() == first.RuntimeKey() {
		t.Fatalf("incorrect correction identity/scope: %+v", second)
	}
	b, err := s.Budget(time.Now().UTC().Format("2006-01-02"))
	if err != nil {
		t.Fatal(err)
	}
	if b.ReservedUSD != job.EstimateUSD {
		t.Fatalf("correction expanded allowance: %+v", b)
	}
	for _, state := range []string{"running", "review", "changes_requested"} {
		if err = s.Transition(job.ID, state, "", "test"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.Admit(job.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"running", "review", "changes_requested"} {
		if err = s.Transition(job.ID, state, "", "test"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.Admit(job.ID, time.Now()); !errors.Is(err, ErrConflict) {
		t.Fatalf("fourth implementation round admitted: %v", err)
	}
}

func TestConsoleUsageRestrictedToOwnNativeAccountSession(t *testing.T) {
	s := testStore(t)
	agent := Agent{ID: "local-console", Owner: "console", Machine: "local", Runtime: "codex", Model: "gpt-6.1-sol", Team: "go", SessionID: "thread"}
	if err := s.Put("local-register", "agents", agent.ID, "console", agent); err != nil {
		t.Fatal(err)
	}
	api := API{Store: s, Principals: []Principal{{Name: "console", Token: "key", Role: "coordinator"}}}
	for _, tc := range []struct {
		billing, session string
		want             int
	}{{"account", "thread", 200}, {"metered", "thread", 403}, {"account", "another-thread", 403}} {
		body := fmt.Sprintf(`{"id":"local-usage","agent_id":"local-console","session_id":%q,"team":"go","model":"gpt-6.1-sol","billing":%q,"cost_kind":"unavailable","input_tokens":10,"output_tokens":2,"cache_read_tokens":0,"day":"2026-11-06"}`, tc.session, tc.billing)
		r := httptest.NewRequest("POST", "/v1/usage", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer key")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("%s %s: got %d want %d: %s", tc.billing, tc.session, w.Code, tc.want, w.Body.String())
		}
	}
}
