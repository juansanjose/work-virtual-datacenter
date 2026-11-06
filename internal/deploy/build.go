package deploy

import (
	"fmt"
	"sort"
	"strings"

	"github.com/juansanjose/virtual-datacenter/internal/devices"
	"github.com/juansanjose/virtual-datacenter/internal/inventory"
	"github.com/juansanjose/virtual-datacenter/internal/render"
	"github.com/juansanjose/virtual-datacenter/internal/workflow"
)

// ArtifactSummary is one device's part of a deployment, for the record the entry point prints.
type ArtifactSummary struct {
	Device string `json:"device"`
	Lines  int    `json:"lines"`
	SHA256 string `json:"sha256"`
}

// ChangeIDFor is the change ID that deploying this artifact revision applies.
func ChangeIDFor(revision string) string { return "fabric-a/rendered-" + sanitize(revision) }

// ChangeFromManifest builds the change that deploys a rendered artifact: the configuration for every
// device the manifest covers, assertions taken from the inventory, and provenance recording the
// manifest, the input revision and a hash per device.
//
// It refuses when an artifact no longer hashes to what the manifest records. That is the point of
// generating a deployment from a manifest at all: the reviewed bytes are supposed to be what gets
// applied, so an artifact edited after rendering is a different artifact.
//
// This lives here rather than in the CLI so that the merge-triggered entry point and the
// change-from-artifact command cannot disagree about what a deployment applies.
func ChangeFromManifest(manifestPath string, inv *inventory.Fabric) (workflow.Change, []ArtifactSummary, error) {
	m, err := render.LoadManifest(manifestPath)
	if err != nil {
		return workflow.Change{}, nil, err
	}
	nodes := map[string]inventory.Node{}
	for _, n := range inv.Nodes {
		nodes[n.Name] = n
	}

	steps := make([]workflow.Step, 0, len(m.Artifacts))
	hashes := map[string]string{}
	var summaries []ArtifactSummary

	for _, a := range m.Artifacts {
		if _, ok := nodes[a.Device]; !ok {
			return workflow.Change{}, nil, fmt.Errorf("artifact device %q is absent from the inventory", a.Device)
		}
		path := m.Abs(manifestPath, a.Path)
		got, err := render.HashFile(path)
		if err != nil {
			return workflow.Change{}, nil, err
		}
		if got != a.SHA256 {
			return workflow.Change{}, nil, fmt.Errorf(
				"%s hashes to %s but the manifest records %s; re-render before deploying, "+
					"the reviewed bytes are not what is on disk", path, got[:12], a.SHA256[:12])
		}
		cfg, _, err := m.Read(manifestPath, a.Device)
		if err != nil {
			return workflow.Change{}, nil, err
		}
		lines := devices.SignificantLines(string(cfg))
		if len(devices.ConfigSessionCommands(string(cfg))) == 0 {
			return workflow.Change{}, nil, fmt.Errorf("the rendered artifact for %s contains no configuration to apply", a.Device)
		}
		steps = append(steps, workflow.Step{Device: a.Device, Config: string(cfg)})
		hashes[a.Device] = got
		summaries = append(summaries, ArtifactSummary{Device: a.Device, Lines: len(lines), SHA256: got})
	}
	sort.Slice(steps, func(i, j int) bool { return steps[i].Device < steps[j].Device })
	sort.Slice(summaries, func(i, j int) bool { return summaries[i].Device < summaries[j].Device })

	// Default assertions come from the inventory, not from imagination: every BGP session a device
	// is supposed to have must be established again after the change.
	var assertions []workflow.Assertion
	for _, st := range steps {
		for _, p := range nodes[st.Device].Peers {
			assertions = append(assertions, workflow.Assertion{Device: st.Device, Kind: "bgp-established", Peer: p.Address})
		}
	}
	// Rollback assertions are deliberately the same sessions: after a rollback the new configuration
	// is gone, but the fabric must still be serviceable.
	rollback := append([]workflow.Assertion{}, assertions...)

	ch := workflow.Change{
		ID: ChangeIDFor(m.Revision),
		Description: fmt.Sprintf("Apply the configuration rendered from inventory revision %s. "+
			"Generated from %s. The artifact hashes recorded in provenance are verified before the change runs, "+
			"so what gets applied is the reviewed bytes.", m.Revision, manifestPath),
		Steps:              steps,
		Assertions:         assertions,
		RollbackAssertions: rollback,
		Provenance:         &workflow.Provenance{Manifest: manifestPath, Revision: m.Revision, Artifacts: hashes},
	}
	return ch, summaries, nil
}

// ManifestRevision is the input revision of the artifact a deployment would apply.
func ManifestRevision(manifestPath string) (string, error) {
	m, err := render.LoadManifest(manifestPath)
	if err != nil {
		return "", err
	}
	return m.Revision, nil
}

// Describe summarizes a deployment for a log line or a record.
func Describe(commit, revision string, summaries []ArtifactSummary) string {
	parts := make([]string, 0, len(summaries))
	for _, s := range summaries {
		parts = append(parts, fmt.Sprintf("%s=%s(%d lines)", s.Device, s.SHA256[:12], s.Lines))
	}
	return fmt.Sprintf("commit %s, revision %s, artifacts %s", short(commit), revision, strings.Join(parts, " "))
}
