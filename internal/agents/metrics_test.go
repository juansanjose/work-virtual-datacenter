package agents

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFailedPRMetricCountsOnlyActivePRsWithoutIdentityLabels(t *testing.T) {
	a := statusAPI(t)
	job := task("metrics-task", "go")
	if err := a.Store.CreateTask(job, "test"); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"open", "merged"} {
		pr := PullRequest{ID: "pr-" + state, TaskID: job.ID, State: state, Checks: "failed"}
		if err := a.Store.Put("insert-"+state, "prs", pr.ID, "test", pr); err != nil {
			t.Fatal(err)
		}
	}
	w := httptest.NewRecorder()
	a.metrics(w)
	out := w.Body.String()
	if !strings.Contains(out, `vdc_agents_pr_failed_checks{team="go"} 1`) {
		t.Fatalf("active failure metric missing: %s", out)
	}
	if strings.Contains(out, "pr-open") || strings.Contains(out, "metrics-task") {
		t.Fatal("unbounded record identities leaked into metric labels")
	}
	if !strings.Contains(out, `vdc_agents_budget_category_usd{category="implementation",kind="limit"} 3`) {
		t.Fatal("category limit missing")
	}
}
