package agents

import (
	"strings"
	"testing"
	"time"
)

func TestImportedReviewNeverDispatchesOrReservesImplementation(t *testing.T) {
	s := testStore(t)
	job := task("construction-review", "go")
	job.ReviewOnly = true
	if err := s.CreateTask(job, "operator"); err != nil {
		t.Fatal(err)
	}
	head := strings.Repeat("c", 40)
	for range 2 {
		if err := s.adoptReview(job, "https://github.com/owner/repo/pull/1", head); err != nil {
			t.Fatal(err)
		}
	}
	var current Task
	if err := s.Get("tasks", job.ID, &current); err != nil {
		t.Fatal(err)
	}
	if current.Status != "review" || current.ApprovalDigest != job.Digest() || current.Attempt != 0 {
		t.Fatalf("wrong adoption state: %+v", current)
	}
	changed := job
	changed.AllowedPaths = []string{"different/"}
	if err := s.adoptReview(changed, current.PRURL, head); err == nil {
		t.Fatal("changed review intent accepted")
	}
	if err := s.Transition(job.ID, "changes_requested", "findings", "codex-supervisor"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Admit(job.ID, time.Now()); err == nil {
		t.Fatal("imported candidate dispatched Hermes")
	}
	budget, err := s.Budget(time.Now().UTC().Format("2006-01-02"))
	if err != nil {
		t.Fatal(err)
	}
	if budget.ReservedUSD != 0 {
		t.Fatal("native review reserved metered implementation spend")
	}
	ordinary := task("ordinary", "go")
	if err := s.CreateTask(ordinary, "console"); err != nil {
		t.Fatal(err)
	}
	if err := s.adoptReview(ordinary, current.PRURL, head); err == nil {
		t.Fatal("ordinary task bypassed worker execution")
	}
}

func TestExpandedReviewScopeKeepsTheActualPRThread(t *testing.T) {
	s := testStore(t)
	old := task("candidate-first", "go")
	old.ReviewOnly = true
	if err := s.CreateTask(old, "operator"); err != nil {
		t.Fatal(err)
	}
	url := "https://github.com/owner/repo/pull/1"
	head := strings.Repeat("c", 40)
	if err := s.adoptReview(old, url, head); err != nil {
		t.Fatal(err)
	}
	a := Agent{ID: "review-first", RootTask: old.ID, Team: "supervisor", Runtime: "codex", Model: "gpt-6.1-sol", SessionID: "actual-native-thread", Heartbeat: time.Now()}
	if err := s.Put("old-agent", "agents", a.ID, "native-codex", a); err != nil {
		t.Fatal(err)
	}
	current := old
	current.ID = "candidate-expanded"
	current.AllowedPaths = []string{"internal/agents/"}
	if err := s.CreateTask(current, "operator"); err != nil {
		t.Fatal(err)
	}
	if err := s.adoptReview(current, url, head); err == nil {
		t.Fatal("second active candidate admitted for one PR")
	}
	if err := s.Transition(old.ID, "blocked", "findings", "codex-supervisor"); err != nil {
		t.Fatal(err)
	}
	if err := s.adoptReview(current, url, head); err != nil {
		t.Fatal(err)
	}
	thread, err := s.reviewThread(current.ID)
	if err != nil || thread.TaskID != current.ID || thread.SessionID != a.SessionID {
		t.Fatalf("scope expansion replaced actual PR thread: %+v %v", thread, err)
	}
}
