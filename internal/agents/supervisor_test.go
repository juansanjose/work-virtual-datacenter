package agents

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewSnapshotPreservesExecutableFiles(t *testing.T) {
	repo, _, _ := candidateFixture(t)
	file := filepath.Join(repo, "docs", "check.sh")
	if err := os.WriteFile(file, []byte("#!/bin/sh\nprintf snapshot-ok\\n"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "docs/check.sh"}, {"update-index", "--chmod=+x", "docs/check.sh"}, {"commit", "-m", "executable fixture"}} {
		if _, err := git(context.Background(), repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	sha, err := git(context.Background(), repo, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "snapshot")
	if err = extractSnapshot(context.Background(), repo, strings.TrimSpace(string(sha)), dest); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(filepath.Join(dest, "docs", "check.sh")).Output()
	if err != nil || !strings.Contains(string(output), "snapshot-ok") {
		t.Fatalf("snapshot executable lost: %q %v", output, err)
	}
}

func TestReviewSnapshotUsesExactCommit(t *testing.T) {
	repo, _, job := candidateFixture(t)
	if err := os.WriteFile(filepath.Join(repo, "docs/guide.md"), []byte("uncommitted local data"), 0600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "snapshot")
	if err := extractSnapshot(context.Background(), repo, job.BaseCommit, dest); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dest, "docs/guide.md"))
	if err != nil || string(b) != "baseline\n" {
		t.Fatalf("snapshot included working-tree changes: %q %v", b, err)
	}
}

func TestReviewCheckRejectsArbitraryCommandsBeforeExecution(t *testing.T) {
	s := testStore(t)
	_, err := runReviewCheck(context.Background(), s, ExecutorConfig{}, ReviewContext{ID: "review", HeadSHA: "head"}, "sh -c 'touch /root/pwned'")
	if err == nil {
		t.Fatal("arbitrary check command accepted")
	}
}

func TestReviewSnapshotAllowsInternalLinksAndRejectsEscapes(t *testing.T) {
	repo, _, _ := candidateFixture(t)
	if err := os.Symlink("guide.md", filepath.Join(repo, "docs/alias.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := git(context.Background(), repo, "add", "docs/alias.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := git(context.Background(), repo, "commit", "-m", "internal link"); err != nil {
		t.Fatal(err)
	}
	sha, err := git(context.Background(), repo, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "snapshot")
	if err = extractSnapshot(context.Background(), repo, strings.TrimSpace(string(sha)), dest); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dest, "docs/alias.md"))
	if err != nil || string(data) != "baseline\n" {
		t.Fatalf("internal link lost: %q %v", data, err)
	}
	if err = os.Symlink("../../../../etc/passwd", filepath.Join(repo, "docs/escape.md")); err != nil {
		t.Fatal(err)
	}
	if _, err = git(context.Background(), repo, "add", "docs/escape.md"); err != nil {
		t.Fatal(err)
	}
	if _, err = git(context.Background(), repo, "commit", "-m", "escape fixture"); err != nil {
		t.Fatal(err)
	}
	sha, err = git(context.Background(), repo, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if err = extractSnapshot(context.Background(), repo, strings.TrimSpace(string(sha)), filepath.Join(t.TempDir(), "unsafe")); err == nil {
		t.Fatal("escaping symlink accepted")
	}
}
