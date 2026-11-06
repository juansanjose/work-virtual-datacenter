package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func candidateFixture(t *testing.T) (string, string, Task) {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "trusted")
	workspace := filepath.Join(t.TempDir(), "candidate")
	for _, dir := range []string{repo, workspace} {
		if err := os.MkdirAll(filepath.Join(dir, "docs"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "docs/guide.md"), []byte("baseline\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	for _, args := range [][]string{{"init"}, {"config", "user.name", "Test"}, {"config", "user.email", "test@example.invalid"}, {"add", "docs/guide.md"}, {"-c", "commit.gpgsign=false", "commit", "-m", "baseline"}} {
		if _, err := git(ctx, repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	sha, err := git(ctx, repo, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	job := task("publish-task", "go")
	job.BaseCommit = strings.TrimSpace(string(sha))
	job.AllowedPaths = []string{"docs/"}
	job.ApprovalDigest = job.Digest()
	job.Status = "review"
	return repo, workspace, job
}

func TestCandidateCannotPublishOutsideScopeOrHostSymlinks(t *testing.T) {
	repo, workspace, job := candidateFixture(t)
	if err := os.WriteFile(filepath.Join(workspace, "docs/guide.md"), []byte("changed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	changes, err := candidateChanges(context.Background(), repo, workspace, job)
	if err != nil || len(changes) != 1 || string(changes[0].Data) != "changed\n" {
		t.Fatalf("wrong candidate %v %v", changes, err)
	}
	if err = os.WriteFile(filepath.Join(workspace, "outside.txt"), []byte("not approved"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = candidateChanges(context.Background(), repo, workspace, job); err == nil {
		t.Fatal("out of scope change accepted")
	}
	if err = os.Remove(filepath.Join(workspace, "outside.txt")); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(t.TempDir(), "operator-secret")
	if err = os.WriteFile(secret, []byte("never publish"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(secret, filepath.Join(workspace, "docs/leak.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err = candidateChanges(context.Background(), repo, workspace, job); err == nil {
		t.Fatal("host symlink accepted")
	}
}

func TestPublicationRetryReusesExistingTreeAndPR(t *testing.T) {
	repo, workspace, job := candidateFixture(t)
	os.WriteFile(filepath.Join(workspace, "docs/guide.md"), []byte("changed\n"), 0600)
	branch := "agents/go/" + job.Digest()[:24]
	commits := 0
	prs := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/repos/owner/repo/git/commits/"+job.BaseCommit:
			fmt.Fprint(w, `{"tree":{"sha":"base-tree"}}`)
		case r.URL.Path == "/repos/owner/repo/git/blobs":
			json.NewEncoder(w).Encode(map[string]string{"sha": blobID([]byte("changed\n"))})
		case r.URL.Path == "/repos/owner/repo/git/trees":
			fmt.Fprint(w, `{"sha":"candidate-tree"}`)
		case strings.Contains(r.URL.Path, "matching-refs"):
			json.NewEncoder(w).Encode([]any{map[string]any{"ref": "refs/heads/" + branch, "object": map[string]string{"sha": "existing-head"}}})
		case r.URL.Path == "/repos/owner/repo/git/commits/existing-head":
			fmt.Fprint(w, `{"tree":{"sha":"candidate-tree"}}`)
		case r.URL.Path == "/repos/owner/repo/git/commits":
			commits++
			http.Error(w, "duplicate commit", 500)
		case r.URL.Path == "/repos/owner/repo/pulls" && r.Method == "GET":
			fmt.Fprint(w, `[{"number":42,"html_url":"https://github.com/owner/repo/pull/42"}]`)
		case r.URL.Path == "/repos/owner/repo/pulls" && r.Method == "POST":
			prs++
			http.Error(w, "duplicate PR", 500)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.Error(w, "unexpected", 500)
		}
	}))
	defer server.Close()
	g := GitHub{Repository: "owner/repo", BaseURL: server.URL, Token: "test"}
	for i := 0; i < 2; i++ {
		p, err := g.Publish(context.Background(), job, repo, workspace)
		if err != nil || p.Number != 42 {
			t.Fatalf("retry failed %+v %v", p, err)
		}
	}
	if commits != 0 || prs != 0 {
		t.Fatalf("duplicate effects: commits=%d PRs=%d", commits, prs)
	}
}
