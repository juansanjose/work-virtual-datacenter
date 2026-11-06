package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBlockedGitHubTaskDoesNotStopOtherReconciliation(t *testing.T) {
	s := testStore(t)
	first := task("a-broken", "go")
	first.Status = "completed"
	first.IssueURL = "https://github.com/owner/repo/issues/1"
	second := task("b-ready", "compute")
	second.Status = "completed"
	second.IssueURL = "https://github.com/owner/repo/issues/2"
	for _, job := range []Task{first, second} {
		job.ApprovalDigest = job.Digest()
		if err := s.Put("seed-"+job.ID, "tasks", job.ID, "test", job); err != nil {
			t.Fatal(err)
		}
	}
	closed := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/issues/1") {
			http.Error(w, "unavailable", 503)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/issues/2") {
			if r.Method == "PATCH" {
				closed = true
				fmt.Fprint(w, `{}`)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"state": "open", "body": "<!-- vdc-task:" + second.ID + ":" + second.Digest() + " -->"})
			return
		}
		t.Errorf("unexpected request: %s", r.URL)
		http.Error(w, "unexpected", 404)
	}))
	defer server.Close()
	g := &GitHub{BaseURL: server.URL, Repository: "owner/repo", Token: "test"}
	err := reconcileGitHubTasks(context.Background(), s, ExecutorConfig{}, g, g)
	if err == nil || !strings.Contains(err.Error(), first.ID) || !closed {
		t.Fatalf("failed task blocked unrelated backlog reconciliation: closed=%t err=%v", closed, err)
	}
}
