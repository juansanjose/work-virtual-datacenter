package workflow

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/juansanjose/virtual-datacenter/internal/render"
)

// Provenance ties a change to the reviewed artifact it was generated from.
//
// A change generated from a rendered artifact has to be verifiable against that artifact.
// Generating it from a manifest is only worth anything if the exact reviewed bytes are what
// gets applied, so a mismatch stops the rollout instead of quietly applying whatever is on
// disk at the moment it runs.
type Provenance struct {
	// Manifest is the manifest the change was generated from.
	Manifest string `yaml:"manifest" json:"manifest"`
	// Revision is the renderer's input revision, as recorded in that manifest.
	Revision string `yaml:"revision" json:"revision"`
	// Artifacts maps device name to the artifact's sha256 as reviewed.
	Artifacts map[string]string `yaml:"artifacts" json:"artifacts"`
}

// VerifyProvenance checks a change against the artifacts it claims to come from.
//
// Two different mismatches are looked for, because they mean different things:
//
//   - an artifact that no longer hashes to what the MANIFEST recorded: the rendered output
//     was edited or replaced after rendering, so the manifest is no longer a description of
//     it;
//   - an artifact that no longer hashes to what the CHANGE recorded: the artifact is fine
//     and is a different revision than the one reviewed for this change.
//
// A change with no provenance is not verified: hand-written changes are legitimate, and
// pretending otherwise would just train people to add a provenance block that means nothing.
func VerifyProvenance(ch Change) error {
	if ch.Provenance == nil {
		return nil
	}
	p := ch.Provenance
	if p.Manifest == "" {
		return fmt.Errorf("change %s has provenance without a manifest", ch.ID)
	}
	m, err := render.LoadManifest(p.Manifest)
	if err != nil {
		return err
	}
	if p.Revision == "" {
		return fmt.Errorf("change %s has provenance without a revision", ch.ID)
	}
	if m.Revision != p.Revision {
		return fmt.Errorf("change %s was generated from revision %s but the manifest %s now says %s",
			ch.ID, p.Revision, p.Manifest, m.Revision)
	}

	var problems []string
	covered := map[string]bool{}
	for _, a := range m.Artifacts {
		covered[a.Device] = true
		path := m.Abs(p.Manifest, a.Path)
		got, err := render.HashFile(path)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", a.Device, err))
			continue
		}
		if got != a.SHA256 {
			problems = append(problems, fmt.Sprintf(
				"%s: %s hashes to %s but the manifest records %s (the rendered output changed after rendering)",
				a.Device, path, got[:12], a.SHA256[:12]))
		}
		want, ok := p.Artifacts[a.Device]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: the manifest covers it but the change does not name it", a.Device))
			continue
		}
		if want != a.SHA256 {
			problems = append(problems, fmt.Sprintf(
				"%s: the change was generated from %s but the manifest records %s",
				a.Device, want, a.SHA256[:12]))
		}
	}

	// A configuration step carries the artifact's bytes inline, so check the copy as well as
	// the file: an edit to either one is an edit to what gets applied.
	for _, st := range ch.Steps {
		if len(st.Commands) != 0 || st.Config == "" {
			problems = append(problems, fmt.Sprintf("%s: artifact-backed steps require reviewed configuration and no extra commands", st.Device))
		}
		if st.Config == "" {
			continue
		}
		want, ok := p.Artifacts[st.Device]
		if !ok {
			continue // already reported by the coverage check
		}
		sum := sha256.Sum256([]byte(st.Config))
		if got := hex.EncodeToString(sum[:]); got != want {
			problems = append(problems, fmt.Sprintf(
				"%s: the configuration carried in the change hashes to %s but provenance records %s",
				st.Device, got[:12], want))
		}
	}

	// Every device the change touches must come from a named artifact: a change that
	// applies a configuration must say whose configuration it is.
	for _, st := range ch.Steps {
		if !covered[st.Device] {
			problems = append(problems, fmt.Sprintf(
				"step targets device %q, which the manifest does not cover (it covers %s)",
				st.Device, strings.Join(m.Devices(), ", ")))
		}
	}

	if len(problems) > 0 {
		return fmt.Errorf("change %s does not match the artifact it was generated from:\n  - %s",
			ch.ID, strings.Join(problems, "\n  - "))
	}
	return nil
}
