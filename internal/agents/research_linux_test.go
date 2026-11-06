package agents

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestResearchSourceCannotEscapeOrBlockBrokerOnFIFO(t *testing.T) {
	repo, _, job := candidateFixture(t)
	root := t.TempDir()
	workspace := filepath.Join(root, "worktrees", job.ID)
	if err := os.MkdirAll(filepath.Join(workspace, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(workspace, "docs/guide.md")
	if err := os.WriteFile(file, []byte("captured source"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := ExecutorConfig{StateDir: root, Repositories: map[string]string{job.Repository: repo}}
	prompt, err := researchPrompt(context.Background(), cfg, job, "explain", []string{"docs/guide.md"})
	if err != nil || !strings.Contains(prompt, "captured source") {
		t.Fatalf("valid capture failed: %v", err)
	}
	secret := filepath.Join(t.TempDir(), "private")
	if err = os.WriteFile(secret, []byte("host-only marker"), 0600); err != nil {
		t.Fatal(err)
	}
	os.Remove(file)
	if err = os.Symlink(secret, file); err != nil {
		t.Fatal(err)
	}
	if prompt, err = researchPrompt(context.Background(), cfg, job, "explain", []string{"docs/guide.md"}); err == nil || strings.Contains(prompt, "host-only marker") {
		t.Fatalf("host source escaped: %q %v", prompt, err)
	}
	os.Remove(file)
	if err = syscall.Mkfifo(file, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := researchPrompt(context.Background(), cfg, job, "explain", []string{"docs/guide.md"})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("non-regular source accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("FIFO hung the broker")
	}
}

func TestExecutorPeerComesFromKernelIdentity(t *testing.T) {
	dir, err := os.MkdirTemp("", "vdc-peer-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	listener, err := net.Listen("unix", filepath.Join(dir, "sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	result := make(chan uint32, 1)
	failure := make(chan error, 1)
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			failure <- err
			return
		}
		defer connection.Close()
		uid, err := executorPeerUID(connection)
		if err != nil {
			failure <- err
			return
		}
		result <- uid
	}()
	client, err := net.Dial("unix", filepath.Join(dir, "sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	select {
	case uid := <-result:
		if uid != uint32(os.Getuid()) {
			t.Fatalf("peer identity is not authenticated: %d", uid)
		}
	case err := <-failure:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("peer lookup did not complete")
	}
}
