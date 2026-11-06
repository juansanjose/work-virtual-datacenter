package agents

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestSharedCheckAdmissionIsDurableAndExclusive(t *testing.T) {
	s := testStore(t)
	review := ReviewContext{ID: "review-test", HeadSHA: "head"}
	var admitted atomic.Int32
	var winner ReviewCheck
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, name := range []string{"go_test", "go_vet", "python_install"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			check, _, err := s.admitReviewCheck(review, name)
			if err == nil {
				admitted.Add(1)
				mu.Lock()
				winner = check
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if admitted.Load() != 1 {
		t.Fatalf("concurrent checks exceeded one slot: %d", admitted.Load())
	}
	winner.Status = "unknown"
	if err := s.Put("lost-transport", "checks", winner.ID, "test", winner); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.admitReviewCheck(ReviewContext{ID: "other-review", HeadSHA: "other"}, "go_test"); err == nil {
		t.Fatal("unresolved check released shared capacity")
	}
	winner.Terminated = true
	winner.Status = "passed"
	if err := s.Put("verified-exit", "checks", winner.ID, "test", winner); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.admitReviewCheck(ReviewContext{ID: "other-review", HeadSHA: "other"}, "go_test"); err != nil {
		t.Fatalf("verified exit did not release capacity: %v", err)
	}
}
