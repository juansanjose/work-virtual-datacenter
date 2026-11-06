// Package render reads the artifact manifest the renderer writes.
//
// It exists so that "which bytes were reviewed" is a thing code can check rather than a
// thing a human is expected to notice. A change generated from an artifact records the
// manifest, the input revision and a hash per device; the manifest records the same
// hashes; and this package is the single place that reads them, so the generator and the
// verifier cannot disagree about what an artifact is.
package render

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Artifact is one rendered device configuration.
type Artifact struct {
	Device string `json:"device"`
	// Path is recorded relative to the artifact root (the directory holding the fabric
	// directory), never as an absolute path: an absolute path would make the manifest
	// environment-specific and break the determinism the pipeline relies on.
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// Manifest is what the renderer writes next to the artifacts.
type Manifest struct {
	Fabric    string     `json:"fabric"`
	Revision  string     `json:"revision"`
	Artifacts []Artifact `json:"artifacts"`
	Inventory struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
	} `json:"inventory"`
}

// LoadManifest reads a manifest.
func LoadManifest(path string) (Manifest, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, fmt.Errorf("read manifest %s: %w", path, err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("parse manifest %s: %w", path, err)
	}
	if m.Fabric == "" || m.Revision == "" || len(m.Artifacts) == 0 {
		return Manifest{}, fmt.Errorf("manifest %s is missing fabric, revision or artifacts", path)
	}
	seen := map[string]bool{}
	for _, a := range m.Artifacts {
		if a.Device == "" || a.Path == "" || seen[a.Device] {
			return Manifest{}, fmt.Errorf("manifest %s has an empty device/path or duplicate device %q", path, a.Device)
		}
		if sum, err := hex.DecodeString(a.SHA256); err != nil || len(sum) != sha256.Size {
			return Manifest{}, fmt.Errorf("manifest %s has an invalid SHA256 for %s", path, a.Device)
		}
		seen[a.Device] = true
	}
	return m, nil
}

// Root is the directory that recorded artifact paths are relative to.
//
// The manifest lives at <root>/<fabric>/manifest.json, so the root is two levels up. This
// is derived rather than stored so that the manifest itself stays free of absolute paths.
func (m Manifest) Root(manifestPath string) string {
	abs, err := filepath.Abs(manifestPath)
	if err != nil {
		abs = manifestPath
	}
	return filepath.Dir(filepath.Dir(abs))
}

// Abs resolves a recorded artifact path against the manifest's root.
func (m Manifest) Abs(manifestPath, recorded string) string {
	if filepath.IsAbs(recorded) {
		return recorded
	}
	return filepath.Join(m.Root(manifestPath), recorded)
}

// HashFile returns the sha256 of a file, in the same form the manifest stores.
func HashFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// Read loads one artifact's bytes.
func (m Manifest) Read(manifestPath, device string) ([]byte, Artifact, error) {
	for _, a := range m.Artifacts {
		if a.Device == device {
			b, err := os.ReadFile(m.Abs(manifestPath, a.Path))
			if err != nil {
				return nil, Artifact{}, fmt.Errorf("read artifact for %s: %w", device, err)
			}
			return b, a, nil
		}
	}
	return nil, Artifact{}, fmt.Errorf("manifest has no artifact for device %q", device)
}

// Devices lists the devices the manifest covers, in manifest order.
func (m Manifest) Devices() []string {
	out := make([]string, 0, len(m.Artifacts))
	for _, a := range m.Artifacts {
		out = append(out, a.Device)
	}
	return out
}
