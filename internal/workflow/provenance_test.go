package workflow

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// renderFixture writes a minimal artifact tree and returns the manifest path. The tree has
// the same shape the renderer produces: <root>/<fabric>/{s1.conf,manifest.json}.
func renderFixture(t *testing.T, revision string, configs map[string]string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "fabric-a")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	type artifact struct {
		Device string `json:"device"`
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
	}
	var artifacts []artifact
	for _, dev := range []string{"s1", "s2"} {
		cfg, ok := configs[dev]
		if !ok {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, dev+".conf"), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(cfg))
		artifacts = append(artifacts, artifact{Device: dev, Path: "fabric-a/" + dev + ".conf", SHA256: hex.EncodeToString(sum[:])})
	}
	m := map[string]any{
		"fabric":    "fabric-a",
		"revision":  revision,
		"artifacts": artifacts,
		"inventory": map[string]string{"path": "inventory/fabric-a.yaml", "sha256": strings.Repeat("a", 64)},
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(manifest, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return manifest
}

func changeFrom(t *testing.T, manifest, revision string) Change {
	t.Helper()
	return Change{
		ID:    "fabric-a/rendered-" + revision,
		Steps: []Step{{Device: "s1", Config: "hostname s1\n"}},
		Provenance: &Provenance{
			Manifest:  manifest,
			Revision:  revision,
			Artifacts: map[string]string{"s1": hashOf(t, filepath.Join(filepath.Dir(manifest), "s1.conf"))},
		},
	}
}

func hashOf(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestVerifyProvenanceAcceptsAMatchingArtifact(t *testing.T) {
	manifest := renderFixture(t, "abc123+deadbeef", map[string]string{"s1": "hostname s1\n", "s2": "hostname s2\n"})
	ch := changeFrom(t, manifest, "abc123+deadbeef")
	// s2 is covered by the manifest but not named by the change: the change only touches s1,
	// so that is a mismatch worth refusing.
	if err := VerifyProvenance(ch); err == nil {
		t.Fatal("a manifest artifact the change does not name must be refused: the change would deploy an unreviewed hash")
	}
	ch.Provenance.Artifacts["s2"] = hashOf(t, filepath.Join(filepath.Dir(manifest), "s2.conf"))
	if err := VerifyProvenance(ch); err != nil {
		t.Fatalf("a change naming exactly the manifest's artifacts must verify: %v", err)
	}
}

func TestVerifyProvenanceRejectsATamperedArtifact(t *testing.T) {
	manifest := renderFixture(t, "abc123+deadbeef", map[string]string{"s1": "hostname s1\n"})
	ch := changeFrom(t, manifest, "abc123+deadbeef")
	// Edit the rendered output after rendering: the manifest no longer describes it.
	if err := os.WriteFile(filepath.Join(filepath.Dir(manifest), "s1.conf"), []byte("hostname hacked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := VerifyProvenance(ch)
	if err == nil {
		t.Fatal("an artifact edited after rendering must be refused")
	}
	if !strings.Contains(err.Error(), "changed after rendering") {
		t.Fatalf("the error should say what happened: %v", err)
	}
}

func TestVerifyProvenanceRejectsAChangedRevision(t *testing.T) {
	manifest := renderFixture(t, "newrev+11111111", map[string]string{"s1": "hostname s1\n"})
	ch := changeFrom(t, manifest, "oldrev+22222222")
	err := VerifyProvenance(ch)
	if err == nil {
		t.Fatal("a change generated from a different revision must be refused")
	}
	if !strings.Contains(err.Error(), "now says") {
		t.Fatalf("the error should name the revision mismatch: %v", err)
	}
}

func TestVerifyProvenanceRejectsAnUncoveredStep(t *testing.T) {
	manifest := renderFixture(t, "abc123+deadbeef", map[string]string{"s1": "hostname s1\n"})
	ch := changeFrom(t, manifest, "abc123+deadbeef")
	ch.Steps = append(ch.Steps, Step{Device: "s9", Commands: []string{"configure terminal", "hostname s9", "end"}})
	err := VerifyProvenance(ch)
	if err == nil {
		t.Fatal("a step for a device the manifest does not cover must be refused")
	}
	if !strings.Contains(err.Error(), "does not cover") {
		t.Fatalf("the error should say the manifest does not cover the device: %v", err)
	}
}

// A hand-written change has nothing to verify, and pretending otherwise would train people
// to paste a provenance block that means nothing.
func TestChangeWithoutProvenanceIsNotVerified(t *testing.T) {
	if err := VerifyProvenance(Change{ID: "hand/written", Steps: []Step{{Device: "s1", Commands: []string{"end"}}}}); err != nil {
		t.Fatalf("a change without provenance must be accepted as hand-written: %v", err)
	}
}

func TestVerifyProvenanceRejectsShortChangeHashWithoutPanic(t *testing.T) {
	manifest := renderFixture(t, "rev", map[string]string{"s1": "hostname s1\n"})
	ch := changeFrom(t, manifest, "rev")
	ch.Provenance.Artifacts["s1"] = "x"
	if err := VerifyProvenance(ch); err == nil {
		t.Fatal("malformed change hash must be refused")
	}
}

func TestVerifyProvenanceRejectsCommandsOutsideArtifact(t *testing.T) {
	manifest := renderFixture(t, "rev", map[string]string{"s1": "hostname s1\n"})
	ch := changeFrom(t, manifest, "rev")
	ch.Steps[0].Commands = []string{"router bgp 65001", "no neighbor 10.1.0.2"}
	if err := VerifyProvenance(ch); err == nil {
		t.Fatal("commands outside reviewed configuration must be refused")
	}
	ch.Steps[0].Config = ""
	if err := VerifyProvenance(ch); err == nil {
		t.Fatal("commands cannot replace reviewed configuration")
	}
}
