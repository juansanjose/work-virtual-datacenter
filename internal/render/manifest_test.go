package render

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadManifestRejectsMalformedArtifacts(t *testing.T) {
	good := Artifact{Device: "s1", Path: "fabric-a/s1.conf", SHA256: strings.Repeat("a", 64)}
	for _, tc := range []struct {
		name      string
		artifacts []Artifact
		valid     bool
	}{
		{"valid", []Artifact{good}, true},
		{"short hash", []Artifact{{Device: good.Device, Path: good.Path, SHA256: "x"}}, false},
		{"nonhex hash", []Artifact{{Device: good.Device, Path: good.Path, SHA256: strings.Repeat("z", 64)}}, false},
		{"missing device", []Artifact{{Path: good.Path, SHA256: good.SHA256}}, false},
		{"missing path", []Artifact{{Device: good.Device, SHA256: good.SHA256}}, false},
		{"duplicate device", []Artifact{good, good}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "manifest.json")
			raw, err := json.Marshal(Manifest{Fabric: "fabric-a", Revision: "rev", Artifacts: tc.artifacts})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			_, err = LoadManifest(path)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v, error=%v", tc.valid, err)
			}
		})
	}
}
