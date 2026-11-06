package agents

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestToolingRecoveryCannotClearCodeFindingsOrExecutedChecks(t *testing.T) {
	for _, withFinding := range []bool{true, false} {
		t.Run(map[bool]string{true: "finding", false: "check"}[withFinding], func(t *testing.T) {
			root := t.TempDir()
			s, err := Open(filepath.Join(root, "state", "agents.db"))
			if err != nil {
				t.Fatal(err)
			}
			job := task("guarded-review", "go")
			approve(t, s, job)
			if _, err = s.Admit(job.ID, time.Now()); err != nil {
				t.Fatal(err)
			}
			for _, state := range []string{"running", "review", "changes_requested"} {
				if err = s.Transition(job.ID, state, "", "test"); err != nil {
					t.Fatal(err)
				}
			}
			head := strings.Repeat("a", 40)
			key := reviewKey(job.ID, head)
			result := ReviewResult{ID: key, HeadSHA: head, Verdict: "changes_requested"}
			if withFinding {
				result.Findings = []ReviewFinding{{Path: "file.go", Line: 1, Body: "Actual finding"}}
			} else {
				if err = s.Put("checked", "checks", key+":go_test", "test", ReviewCheck{HeadSHA: head, Status: "failed"}); err != nil {
					t.Fatal(err)
				}
			}
			if err = s.Put("review", "reviews", key, "test", result); err != nil {
				t.Fatal(err)
			}
			s.Close()
			err = RetryToolingReview(context.Background(), ExecutorConfig{StateDir: root}, job.ID, head)
			expected := "independent checks"
			if withFinding {
				expected = "code review findings"
			}
			if err == nil || !strings.Contains(err.Error(), expected) {
				t.Fatalf("recovery bypassed review evidence guard: %v", err)
			}
		})
	}
}

func TestConfirmedUnknownCheckCanBeRetriedWithoutClearingCodeFailures(t *testing.T) {
	for _, status := range []string{"unknown", "unavailable", "failed"} {
		t.Run(status, func(t *testing.T) {
			root := t.TempDir()
			s, err := Open(filepath.Join(root, "state", "agents.db"))
			if err != nil {
				t.Fatal(err)
			}
			job := task("retry-outcome", "go")
			job.ReviewOnly = true
			if err = s.CreateTask(job, "operator"); err != nil {
				t.Fatal(err)
			}
			head := strings.Repeat("a", 40)
			if err = s.adoptReview(job, "https://github.com/owner/repo/pull/1", head); err != nil {
				t.Fatal(err)
			}
			check := ReviewCheck{ID: reviewKey(job.ID, head) + ":go_test", HeadSHA: head, Status: status, Terminated: true, Output: "test assertion failed"}
			if err = s.Put("prior-check", "checks", check.ID, "test", check); err != nil {
				t.Fatal(err)
			}
			s.Close()
			err = AuthorizeCheckRetry(ExecutorConfig{StateDir: root}, job.ID, head)
			if status == "failed" {
				if err == nil {
					t.Fatal("code assertion failure retried as infrastructure")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			s, err = Open(filepath.Join(root, "state", "agents.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if err = s.Get("checks", check.ID, &check); err != nil {
				t.Fatal(err)
			}
			if check.Status != "retry_authorized" || !check.Terminated {
				t.Fatalf("verified unknown outcome remained stuck: %+v", check)
			}
		})
	}
}
