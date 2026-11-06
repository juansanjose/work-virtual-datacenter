package agents

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReviewScopeCancellationStopsItsDriver(t *testing.T) {
	s := testStore(t)
	job := task("cancel-review", "go")
	job.ReviewOnly = true
	if err := s.CreateTask(job, "operator"); err != nil {
		t.Fatal(err)
	}
	if err := s.adoptReview(job, "https://github.com/owner/repo/pull/1", strings.Repeat("a", 40)); err != nil {
		t.Fatal(err)
	}
	if err := s.Get("tasks", job.ID, &job); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	stopped := make(chan struct{})
	done := make(chan struct{})
	go func() { defer close(done); watchReviewScope(ctx, s, job, func() { close(stopped) }) }()
	if err := s.Transition(job.ID, "cancelled", "operator cancellation", "operator"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("cancelled review scope did not stop its driver")
	}
	<-done
}

func TestAuthorizedToolingRetryRequiresTerminationAndKeepsSession(t *testing.T) {
	s := testStore(t)
	head := strings.Repeat("a", 40)
	a := Agent{ID: "review-test", RootTask: "task", Team: "supervisor", Runtime: "codex", Model: "gpt-6.1-sol", Status: "failed", TerminalID: "old", SessionID: "native-thread", RuntimeAttempt: 1, RuntimeLaunched: true}
	if err := s.Put("reviewer", "agents", a.ID, "test", a); err != nil {
		t.Fatal(err)
	}
	check := ReviewCheck{ID: a.ID + ":go_test", HeadSHA: head, Name: "go_test", Status: "retry_authorized", Terminated: true}
	if err := s.Put("retry-check", "checks", check.ID, "operator", check); err != nil {
		t.Fatal(err)
	}
	terminal := Terminal{ID: "old", State: "finished"}
	if _, err := s.prepareSupervisorRetry(a, head, terminal, false); err == nil {
		t.Fatal("unproven reviewer termination accepted")
	}
	next, err := s.prepareSupervisorRetry(a, head, terminal, true)
	if err != nil {
		t.Fatal(err)
	}
	if next.RuntimeAttempt != 2 || next.Status != "registered" || next.TerminalID != "" || next.SessionID != a.SessionID || next.RuntimeLaunched {
		t.Fatalf("retry was not rearmed safely: %+v", next)
	}
	if reviewerContainerName(a.ID, 1) == reviewerContainerName(a.ID, 2) || len(reviewerTerminalName(a.ID, 2)) > 32 {
		t.Fatal("retry handle collides or exceeds Core limit")
	}
	if _, err = s.prepareSupervisorRetry(a, head, terminal, true); err == nil {
		t.Fatal("duplicate recovery advanced the attempt")
	}
	next.TerminalID = "retry"
	next.Heartbeat = time.Now()
	if err = s.Put("retry-running", "agents", a.ID, "test", next); err != nil {
		t.Fatal(err)
	}
	result := ReviewResult{HeadSHA: head, Findings: []ReviewFinding{{Path: "file.go", Line: 1, Body: "real issue"}}}
	if err = s.Put("real-findings", "reviews", a.ID, "native-codex", result); err != nil {
		t.Fatal(err)
	}
	if _, err = s.prepareSupervisorRetry(next, head, Terminal{State: "finished"}, true); err == nil {
		t.Fatal("tooling recovery erased code findings")
	}
}

func TestObservedReviewerDriverRefreshesHeartbeat(t *testing.T) {
	s := testStore(t)
	job := task("review-heartbeat", "go")
	job.ReviewOnly = true
	if err := s.CreateTask(job, "operator"); err != nil {
		t.Fatal(err)
	}
	head := strings.Repeat("a", 40)
	if err := s.adoptReview(job, "https://github.com/owner/repo/pull/1", head); err != nil {
		t.Fatal(err)
	}
	if err := s.Get("tasks", job.ID, &job); err != nil {
		t.Fatal(err)
	}
	a := Agent{ID: reviewKey(job.ID, head), RootTask: job.ID, Team: "supervisor", Status: "running", TerminalID: "t-check", Heartbeat: time.Now().Add(-time.Hour)}
	if err := s.Put("reviewer-heartbeat", "agents", a.ID, "test", a); err != nil {
		t.Fatal(err)
	}
	core := filepath.Join(t.TempDir(), "core")
	data := `#!/bin/sh
cat <<'JSON'
{"address":"t-check","state":"live","foreground":{"argv":["/usr/local/bin/vdc-agent-control","agents","review","--task","review-heartbeat"]}}
JSON
`
	if err := os.WriteFile(core, []byte(data), 0700); err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	if err := launchSupervisor(context.Background(), s, ExecutorConfig{HerdrBinary: core, ReviewerRunner: "runner"}, job, PullRequest{HeadSHA: head}); err != nil {
		t.Fatal(err)
	}
	if err := s.Get("agents", a.ID, &a); err != nil {
		t.Fatal(err)
	}
	if a.Heartbeat.Before(before) || a.Status != "running" {
		t.Fatalf("observed live reviewer remained stale: %+v", a)
	}
}
