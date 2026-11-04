package deploy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/juansanjose/virtual-datacenter/internal/render"
)

// ArtifactsInCommit verifies that the commit the event names contains exactly the artifacts that are
// about to be deployed.
//
// This is what "deploy the exact reviewed artifact hash" has to mean, and comparing the event's
// commit with HEAD is not enough on its own: an artifact rendered from an uncommitted change leaves
// HEAD where it was while the bytes on disk are something nobody merged. So the bytes are compared
// with the bytes in the commit, per artifact, and a mismatch is a refusal that names both hashes.
func ArtifactsInCommit(commit string, m render.Manifest, manifestPath string) error {
	top, err := gitTopLevel()
	if err != nil {
		return err
	}

	// The manifest is pinned first, because it is the document that says which bytes were reviewed:
	// a manifest that is not in the commit is a claim without evidence. Measured on 2026-11-04,
	// without this check a rewritten manifest deployed happily -- every other check compares the
	// manifest with something else, and nothing compared the manifest with the commit.
	abs, err := filepath.Abs(manifestPath)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(top, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("%s is outside the repository at %s", manifestPath, top)
	}
	committedManifest, err := gitShow(commit, rel)
	if err != nil {
		return fmt.Errorf("commit %s does not contain %s: the manifest being deployed was not reviewed at that commit", short(commit), rel)
	}
	onDiskManifest, err := os.ReadFile(abs)
	if err != nil {
		return fmt.Errorf("read %s: %w", manifestPath, err)
	}
	if !bytes.Equal(committedManifest, onDiskManifest) {
		return fmt.Errorf("%s differs from the version in commit %s: the manifest on disk is not the reviewed one",
			rel, short(commit))
	}

	for _, a := range m.Artifacts {
		path := m.Abs(manifestPath, a.Path)
		rel, err := filepath.Rel(top, path)
		if err != nil || strings.HasPrefix(rel, "..") {
			return fmt.Errorf("%s is outside the repository at %s", path, top)
		}
		blob, err := gitShow(commit, rel)
		if err != nil {
			return fmt.Errorf("commit %s does not contain %s, so the artifact being deployed was not reviewed at that commit",
				short(commit), rel)
		}
		got := sha256Hex(blob)
		if got != a.SHA256 {
			return fmt.Errorf("%s on disk hashes to %s but commit %s contains %s: the artifacts are not the reviewed ones (uncommitted render?)",
				rel, got[:12], short(commit), a.SHA256[:12])
		}
	}
	return nil
}

// sha256Hex is the hash form the manifest stores.
func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// gitTopLevel is the repository root, so artifact paths can be looked up in a commit.
func gitTopLevel() (string, error) {
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", fmt.Errorf("cannot find the repository root (is this a git checkout?): %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// gitShow reads one file as it is in a commit.
func gitShow(commit, path string) ([]byte, error) {
	out, err := exec.Command("git", "show", fmt.Sprintf("%s:%s", commit, filepath.ToSlash(path))).Output()
	if err != nil {
		return nil, err
	}
	return out, nil
}
