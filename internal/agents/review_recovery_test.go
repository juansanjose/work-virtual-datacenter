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
