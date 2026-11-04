package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juansanjose/virtual-datacenter/internal/render"
)

// fixtureRepo builds a throwaway repository with an artifact tree in it, so the commit check can be
// exercised for real instead of being argued about.
func fixtureRepo(t *testing.T) (dir, manifestPath, commit string) {
	t.Helper()
	dir = t.TempDir()
	run := func(args ...string) string {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v (%s)", args, err, out)
		}
		return string(out)
	}
	run("git", "init", "-q", "-b", "main")
	run("git", "config", "user.email", "lab@example.invalid")
	run("git", "config", "user.name", "lab")

	fabricDir := filepath.Join(dir, "artifacts", "fabric-a")
	if err := os.MkdirAll(fabricDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "hostname s1\n"
	if err := os.WriteFile(filepath.Join(fabricDir, "s1.conf"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256Hex([]byte(cfg))
	manifest := "{\n \"fabric\": \"fabric-a\",\n \"revision\": \"rev+1\",\n"
	manifest += " \"inventory\": {\"path\": \"inventory/fabric-a.yaml\", \"sha256\": \"x\"},\n"
	manifest += " \"artifacts\": [{\"device\": \"s1\", \"path\": \"fabric-a/s1.conf\", \"sha256\": \"" + sum + "\"}]\n}\n"
	manifestPath = filepath.Join(fabricDir, "manifest.json")
	if err := os.WriteFile(manifestPath, []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	run("git", "add", "-A")
	run("git", "commit", "-q", "-m", "artifacts")
	commit = trimNewline(run("git", "rev-parse", "HEAD"))

	// The git commands inside ArtifactsInCommit run in the test process's directory, so point the
	// tests at the fixture repository for the duration.
	t.Chdir(dir)
	return dir, manifestPath, commit
}

func trimNewline(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}

func TestArtifactsInCommitAcceptsTheCommittedArtifact(t *testing.T) {
	_, manifestPath, commit := fixtureRepo(t)
	m, err := render.LoadManifest(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := ArtifactsInCommit(commit, m, manifestPath); err != nil {
		t.Fatalf("the committed artifact must verify: %v", err)
	}
}

// The case HEAD alone would miss: the artifact was re-rendered and the new bytes were never
// committed, so the tree commit is unchanged while the bytes on disk are not the reviewed ones.
//
// Note the division of labour, which this test makes explicit: this function compares the commit
// with the MANIFEST, and ChangeFromManifest compares the manifest with what is on disk. Together
// they pin the on-disk bytes to the commit, and neither is sufficient alone.
func TestArtifactsInCommitRejectsARenderThatWasNeverCommitted(t *testing.T) {
	_, manifestPath, commit := fixtureRepo(t)
	// A re-render changes the artifact and the manifest's record of it.
	newCfg := []byte("hostname hacked\n")
	if err := os.WriteFile(filepath.Join(filepath.Dir(manifestPath), "s1.conf"), newCfg, 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := render.LoadManifest(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	m.Artifacts[0].SHA256 = sha256Hex(newCfg) // the manifest as the renderer would now write it

	err = ArtifactsInCommit(commit, m, manifestPath)
	if err == nil {
		t.Fatal("an artifact that is not in the commit must be refused")
	}
	if !strings.Contains(err.Error(), "not the reviewed ones") {
		t.Fatalf("the refusal should say what happened: %v", err)
	}
}

func TestArtifactsInCommitRejectsAManifestThatIsNotInTheCommit(t *testing.T) {
	_, manifestPath, commit := fixtureRepo(t)
	m, err := render.LoadManifest(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	// The smallest realistic tamper: one extra byte in the manifest, which no commit contains.
	b, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, append(b, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	err = ArtifactsInCommit(commit, m, manifestPath)
	if err == nil {
		t.Fatal("a manifest that is not in the commit must be refused")
	}
	if !strings.Contains(err.Error(), "not the reviewed one") {
		t.Fatalf("the refusal should say what happened: %v", err)
	}
}

func TestArtifactsInCommitRejectsACommitWithoutTheArtifact(t *testing.T) {
	dir, manifestPath, _ := fixtureRepo(t)
	// A commit from before the artifacts existed.
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("nothing here yet\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"git", "add", "README.md"}, {"git", "commit", "-q", "-m", "before artifacts"}} {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		_ = cmd.Run()
	}

	m, err := render.LoadManifest(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	// An artifact the commit does not contain at all.
	m.Artifacts[0].Path = "fabric-a/does-not-exist.conf"
	if err := ArtifactsInCommit("HEAD", m, manifestPath); err == nil {
		t.Fatal("an artifact missing from the commit must be refused")
	}
}
