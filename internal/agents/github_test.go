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

func TestProtectedAndUnapprovedChangesNeverAutoMerge(t *testing.T) {
	for _, name := range []string{"internal/agents/api.go", ".github/workflows/test.yml", "go.mod", "platform/k8s/a.yaml", "docs/AGENTS.md", "cmd/vdc/main.go", "../../etc/passwd"} {
		ok, _ := AutoMergeScope([]GitHubFile{{Filename: name}}, []string{name})
		if ok {
			t.Fatalf("protected path eligible: %s", name)
		}
	}
	if ok, _ := AutoMergeScope([]GitHubFile{{Filename: "docs/runbook.md", Previous: "internal/agents/api.go"}}, []string{"docs/", "internal/agents/"}); ok {
		t.Fatal("protected rename bypassed scope")
	}
	if ok, _ := AutoMergeScope([]GitHubFile{{Filename: "internal/helper/new.go"}}, []string{"docs/"}); ok {
		t.Fatal("unapproved scope eligible")
	}
	if ok, _ := AutoMergeScope([]GitHubFile{{Filename: "docs/guide.md"}}, []string{"docs/"}); !ok {
		t.Fatal("ordinary approved documentation refused")
	}
}

func TestNewHeadInvalidatesReview(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/repos/owner/repo/pulls/1":
			fmt.Fprint(w, `{"number":1,"html_url":"https://github.com/owner/repo/pull/1","state":"open","changed_files":1,"head":{"sha":"new-head"},"base":{"ref":"main"},"user":{"login":"author"}}`)
		case strings.HasSuffix(r.URL.Path, "/files"):
			fmt.Fprint(w, `[{"filename":"docs/guide.md","status":"modified"}]`)
		case strings.HasSuffix(r.URL.Path, "/status"):
			fmt.Fprint(w, `{"state":"success","total_count":1}`)
		case strings.HasSuffix(r.URL.Path, "/check-runs"):
			fmt.Fprint(w, `{"total_count":1,"check_runs":[{"name":"Go tests","status":"completed","conclusion":"success"}]}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.Error(w, "unexpected", 404)
		}
	}))
	defer server.Close()
	g := GitHub{BaseURL: server.URL, Repository: "owner/repo", Token: "test"}
	old := PullRequest{HeadSHA: "old-head", ReviewedSHA: "old-head", Review: "approved", LowRisk: true, Eligible: true}
	job := task("job", "go")
	job.AllowedPaths = []string{"docs/"}
	p, err := g.Snapshot(context.Background(), 1, job, old)
	if err != nil {
		t.Fatal(err)
	}
	if p.Eligible || p.ReviewedSHA != "" || p.Review != "pending" || p.LowRisk {
		t.Fatalf("stale review survived new head: %+v", p)
	}
}

func TestReviewRequiresDifferentIdentityAndExactHead(t *testing.T) {
	posted := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			posted++
			t.Error("unsafe review posted")
		}
		if r.URL.Path == "/user" {
			fmt.Fprint(w, `{"login":"same-author"}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/pulls/1") {
			fmt.Fprint(w, `{"number":1,"head":{"sha":"head"},"user":{"login":"same-author"}}`)
			return
		}
		http.Error(w, "unexpected", 404)
	}))
	defer server.Close()
	g := GitHub{BaseURL: server.URL, Repository: "owner/repo", Token: "test"}
	for _, sha := range []string{"old", "head"} {
		_, err := g.SubmitReview(context.Background(), 1, ReviewResult{ID: "review-1", HeadSHA: sha, Verdict: "approve", Tests: []string{"go test ./..."}})
		if err == nil {
			t.Fatalf("unsafe review accepted for %s", sha)
		}
	}
	if posted != 0 {
		t.Fatal("review was posted")
	}
}

func TestRequiredChecksCannotBeReplacedByUnrelatedSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/status") {
			json.NewEncoder(w).Encode(map[string]any{"state": "success", "total_count": 1})
			return
		}
		fmt.Fprint(w, `{"total_count":1,"check_runs":[{"name":"Unrelated bot","status":"completed","conclusion":"success"}]}`)
	}))
	defer server.Close()
	g := GitHub{BaseURL: server.URL, Repository: "owner/repo", Token: "test"}
	state, err := g.Checks(context.Background(), "head")
	if err != nil || state != "missing" {
		t.Fatalf("unrelated success satisfied test gate: %s %v", state, err)
	}
}

func TestMergeRechecksBaseAndCurrentNativeApproval(t *testing.T) {
	base := strings.Repeat("a", 40)
	for _, scenario := range []string{"approved", "dismissed", "base-moved", "base-moves-before-put", "foreign-reviewer"} {
		t.Run(scenario, func(t *testing.T) {
			puts, reads := 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == "PUT":
					puts++
					fmt.Fprint(w, `{"merged":true}`)
				case r.URL.Path == "/repos/owner/repo/pulls/1":
					reads++
					actual := base
					if scenario == "base-moved" || scenario == "base-moves-before-put" && reads > 1 {
						actual = strings.Repeat("b", 40)
					}
					json.NewEncoder(w).Encode(map[string]any{"state": "open", "head": map[string]string{"sha": "head"}, "base": map[string]string{"ref": "main", "sha": actual}})
				case strings.HasSuffix(r.URL.Path, "/reviews"):
					state, author := "APPROVED", "native-reviewer"
					if scenario == "dismissed" {
						state = "DISMISSED"
					}
					if scenario == "foreign-reviewer" {
						author = "someone-else"
					}
					json.NewEncoder(w).Encode([]any{map[string]any{"id": 1, "commit_id": "head", "state": state, "body": "<!-- vdc-review:review-one -->", "user": map[string]string{"login": author}}})
				case strings.HasSuffix(r.URL.Path, "/status"):
					fmt.Fprint(w, `{"state":"success","total_count":1}`)
				case strings.HasSuffix(r.URL.Path, "/check-runs"):
					fmt.Fprint(w, `{"total_count":1,"check_runs":[{"name":"Go tests","status":"completed","conclusion":"success"}]}`)
				default:
					t.Errorf("unexpected merge request %s", r.URL)
					http.Error(w, "unexpected", 404)
				}
			}))
			defer server.Close()
			g := GitHub{BaseURL: server.URL, Repository: "owner/repo", Token: "test", ReviewerLogin: "native-reviewer"}
			err := g.Merge(context.Background(), 1, PullRequest{Eligible: true, HeadSHA: "head", ReviewedSHA: "head", BaseSHA: base})
			if scenario == "approved" {
				if err != nil || puts != 1 {
					t.Fatalf("valid merge refused: %d %v", puts, err)
				}
			} else if err == nil || puts != 0 {
				t.Fatalf("stale merge accepted: %d %v", puts, err)
			}
		})
	}
}
