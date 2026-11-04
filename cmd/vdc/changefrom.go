package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/juansanjose/virtual-datacenter/internal/devices"
	"github.com/juansanjose/virtual-datacenter/internal/inventory"
	"github.com/juansanjose/virtual-datacenter/internal/render"
	"github.com/juansanjose/virtual-datacenter/internal/workflow"
)

// changeFromArtifactCmd turns a rendered artifact tree into a change file.
//
// This is the join between the two halves of the requirement: the inventory revision and
// the artifact hashes identify WHAT is being deployed, and the change file is the unit the
// rollout engine and the Temporal workflow execute, retry and replay.
//
// The change ID is derived from the manifest revision, so generating a change for the same
// artifact twice produces the same ID, and because the workflow ID is derived from the
// change ID, a replayed submission returns the earlier execution instead of starting a
// second rollout.
//
// Refusing on a hash mismatch is the point of generating from a manifest at all: the
// reviewed bytes are supposed to be what gets applied, and an artifact edited after
// rendering is a different artifact.
func changeFromArtifactCmd(args []string) int {
	fs := flag.NewFlagSet("change from artifact", flag.ContinueOnError)
	manifestPath := fs.String("manifest", "artifacts/fabric-a/manifest.json", "artifact manifest to deploy")
	invPath := fs.String("inventory", "", "inventory to derive the default assertions from (default: the one the manifest names)")
	out := fs.String("out", "", "change file to write (default changes/rendered-<revision>.yaml)")
	if err := fs.Parse(args); err != nil {
		return exitError
	}

	m, err := render.LoadManifest(*manifestPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}

	inv := *invPath
	if inv == "" {
		inv = m.Inventory.Path
	}
	fab, err := inventory.Load(inv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n(pass --inventory if the manifest's inventory path is not usable from here)\n", err)
		return exitError
	}
	nodes := map[string]inventory.Node{}
	for _, n := range fab.Nodes {
		nodes[n.Name] = n
	}

	steps := make([]workflow.Step, 0, len(m.Artifacts))
	hashes := map[string]string{}
	for _, a := range m.Artifacts {
		path := m.Abs(*manifestPath, a.Path)
		got, err := render.HashFile(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return exitError
		}
		if got != a.SHA256 {
			fmt.Fprintf(os.Stderr,
				"error: %s hashes to %s but the manifest records %s\nre-render before generating a change; the reviewed bytes are not what is on disk\n",
				path, got[:12], a.SHA256[:12])
			return exitError
		}
		cfg, _, err := m.Read(*manifestPath, a.Device)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return exitError
		}
		if len(devices.ConfigSessionCommands(string(cfg))) == 0 {
			fmt.Fprintf(os.Stderr, "error: the rendered artifact for %s contains no configuration to apply\n", a.Device)
			return exitError
		}
		// The configuration itself, not a prepared command list: the engine reconciles it
		// against the device, so what the artifact does not contain is taken away as well as
		// what it does. A command list can only ever say what to add.
		steps = append(steps, workflow.Step{Device: a.Device, Config: string(cfg)})
		hashes[a.Device] = got
	}
	sort.Slice(steps, func(i, j int) bool { return steps[i].Device < steps[j].Device })

	// Default assertions come from the inventory, not from imagination: every BGP session
	// this device is supposed to have must be established. The file is reviewable, so a
	// reviewer can add whatever else the specific change needs.
	var assertions []workflow.Assertion
	for _, st := range steps {
		for _, p := range nodes[st.Device].Peers {
			assertions = append(assertions, workflow.Assertion{Device: st.Device, Kind: "bgp-established", Peer: p.Address})
		}
	}
	// Rollback assertions are deliberately the same sessions: after a rollback the new
	// configuration is gone, but the fabric must still be serviceable.
	rollback := append([]workflow.Assertion{}, assertions...)

	id := "fabric-a/rendered-" + sanitizeRevision(m.Revision)
	ch := workflow.Change{
		ID: id,
		Description: fmt.Sprintf("Apply the configuration rendered from inventory revision %s. "+
			"Generated from %s. The artifact hashes recorded in provenance are verified before the change runs, "+
			"so what gets applied is the reviewed bytes.", m.Revision, *manifestPath),
		Steps:              steps,
		Assertions:         assertions,
		RollbackAssertions: rollback,
		Provenance:         &workflow.Provenance{Manifest: *manifestPath, Revision: m.Revision, Artifacts: hashes},
	}

	raw, err := yaml.Marshal(ch)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: encode change:", err)
		return exitError
	}
	outPath := *out
	if outPath == "" {
		outPath = filepath.Join("changes", "rendered-"+sanitizeRevision(m.Revision)+".yaml")
	}
	if dir := filepath.Dir(outPath); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return exitError
		}
	}
	if err := os.WriteFile(outPath, raw, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	fmt.Printf("change  %s\n", id)
	fmt.Printf("from    %s (revision %s)\n", *manifestPath, m.Revision)
	fmt.Printf("devices %s\n", strings.Join(m.Devices(), ", "))
	for _, st := range steps {
		fmt.Printf("  %-4s %d significant line(s) of rendered configuration\n", st.Device, len(devices.SignificantLines(st.Config)))
	}
	fmt.Printf("wrote   %s\n", outPath)
	return exitOK
}

// sanitizeRevision makes a renderer revision safe for a file name and a change ID.
func sanitizeRevision(rev string) string {
	return strings.NewReplacer("+", "-", "/", "-", " ", "-").Replace(rev)
}
