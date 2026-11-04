package lease

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)

func TestAcquireThenReleaseLeavesNothingBehind(t *testing.T) {
	dir := t.TempDir()
	l, err := Acquire(dir, "s1", "deploy:one", time.Minute, t0)
	if err != nil {
		t.Fatal(err)
	}
	if l.StolenFrom != "" {
		t.Fatalf("a fresh lease was not stolen from anybody: %+v", l)
	}
	if got, err := List(dir); err != nil || len(got) != 1 || got[0].Owner != "deploy:one" {
		t.Fatalf("expected one lease held by deploy:one, got %+v (%v)", got, err)
	}
	if err := Release(dir, "deploy:one", []string{"s1"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := List(dir); len(got) != 0 {
		t.Fatalf("release left %d lease(s) behind", len(got))
	}
	// A retried release must be harmless.
	if err := Release(dir, "deploy:one", []string{"s1"}); err != nil {
		t.Fatalf("releasing what is not held must not be an error: %v", err)
	}
}

func TestSecondWriterIsRefusedAndToldWhoHoldsIt(t *testing.T) {
	dir := t.TempDir()
	if _, err := Acquire(dir, "s1", "deploy:one", time.Minute, t0); err != nil {
		t.Fatal(err)
	}
	_, err := Acquire(dir, "s1", "deploy:two", time.Minute, t0.Add(time.Second))
	if err == nil {
		t.Fatal("a second writer must be refused")
	}
	var held *HeldError
	if !errors.As(err, &held) {
		t.Fatalf("the refusal must name the holder, got %T: %v", err, err)
	}
	if held.Owner != "deploy:one" {
		t.Fatalf("the refusal named %q", held.Owner)
	}
	for _, want := range []string{"s1", "deploy:one", "until"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal should mention %q: %v", want, err)
		}
	}
	// And the holder's lease must be untouched by the attempt.
	still, err := Read(dir, "s1")
	if err != nil || still.Owner != "deploy:one" {
		t.Fatalf("the refusal damaged the existing lease: %+v (%v)", still, err)
	}
}

func TestAnExpiredLeaseIsTakenOverAndTheTakeoverIsRecorded(t *testing.T) {
	dir := t.TempDir()
	if _, err := Acquire(dir, "s1", "crashy-rollout", time.Minute, t0); err != nil {
		t.Fatal(err)
	}
	// The original holder never released it: a rollout that died.
	l, err := Acquire(dir, "s1", "deploy:next", time.Minute, t0.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("an expired lease must not wedge the fabric: %v", err)
	}
	if l.StolenFrom != "crashy-rollout" {
		t.Fatalf("the takeover must record who had it, got %q", l.StolenFrom)
	}
	if l.Expires.Sub(l.Taken) != time.Minute {
		t.Fatalf("the ttl was not honoured: %+v", l)
	}
}

func TestReleaseByAnotherOwnerIsRefused(t *testing.T) {
	dir := t.TempDir()
	if _, err := Acquire(dir, "s1", "deploy:one", time.Minute, t0); err != nil {
		t.Fatal(err)
	}
	err := Release(dir, "deploy:two", []string{"s1"})
	if err == nil {
		t.Fatal("a late release must not free somebody else's lease")
	}
	if !strings.Contains(err.Error(), "not by deploy:two") {
		t.Fatalf("the refusal should say who holds it: %v", err)
	}
	if still, rerr := Read(dir, "s1"); rerr != nil || still.Owner != "deploy:one" {
		t.Fatalf("the lease was freed anyway: %+v (%v)", still, rerr)
	}
}

func TestAcquireAllIsAllOrNothing(t *testing.T) {
	dir := t.TempDir()
	if _, err := Acquire(dir, "s2", "somebody-else", time.Minute, t0); err != nil {
		t.Fatal(err)
	}
	_, err := AcquireAll(dir, "deploy:one", time.Minute, []string{"s1", "s2"}, t0)
	if err == nil {
		t.Fatal("a fabric with one busy device must not be half-acquired")
	}
	if _, rerr := Read(dir, "s1"); !errors.Is(rerr, os.ErrNotExist) {
		t.Fatalf("s1 was left leased by a failed acquisition: %v", rerr)
	}
	if held, _ := Read(dir, "s2"); held.Owner != "somebody-else" {
		t.Fatalf("the other lease was disturbed: %+v", held)
	}
}

func TestConcurrentAcquisitionsHaveExactlyOneWinner(t *testing.T) {
	dir := t.TempDir()
	const n = 12
	var wg sync.WaitGroup
	wins := make(chan string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			owner := string(rune('a' + i))
			if _, err := Acquire(dir, "s1", owner, time.Minute, t0); err == nil {
				wins <- owner
			}
		}(i)
	}
	wg.Wait()
	close(wins)
	var winners []string
	for w := range wins {
		winners = append(winners, w)
	}
	if len(winners) != 1 {
		t.Fatalf("expected exactly one winner, got %d: %v", len(winners), winners)
	}
	held, err := Read(dir, "s1")
	if err != nil || held.Owner != winners[0] {
		t.Fatalf("the file does not agree with the winner: %+v (%v)", held, err)
	}
}

func TestListSurvivesAnEmptyDirectoryAndSkipsScratchFiles(t *testing.T) {
	dir := t.TempDir()
	if got, err := List(filepath.Join(dir, "does-not-exist")); err != nil || got != nil {
		t.Fatalf("listing where nothing was ever taken must be empty, not an error: %v", err)
	}
	if _, err := Acquire(dir, "s1", "me", time.Minute, t0); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "s1.json.tmp"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := List(dir)
	if err != nil || len(got) != 1 {
		t.Fatalf("scratch files are not leases: %+v (%v)", got, err)
	}
}
