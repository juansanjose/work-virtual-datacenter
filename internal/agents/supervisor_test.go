package agents

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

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
