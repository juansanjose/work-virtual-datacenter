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
