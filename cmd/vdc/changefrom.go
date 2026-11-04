package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/juansanjose/virtual-datacenter/internal/deploy"
	"github.com/juansanjose/virtual-datacenter/internal/inventory"
	"github.com/juansanjose/virtual-datacenter/internal/render"
)

// changeFromArtifactCmd turns a rendered artifact tree into a change file.
//
// The change itself is built by internal/deploy -- the same code the merge-triggered entry point
// uses -- so the two cannot disagree about what a deployment applies. The change ID is derived from
// the manifest revision, so generating a change for the same artifact twice produces the same ID,
// and because the workflow ID is derived from the change ID, a replayed submission returns the
// earlier execution instead of starting a second rollout.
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

	ch, summaries, err := deploy.ChangeFromManifest(*manifestPath, fab)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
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
	fmt.Printf("change  %s\n", ch.ID)
	fmt.Printf("from    %s (revision %s)\n", *manifestPath, m.Revision)
	fmt.Printf("devices %s\n", strings.Join(m.Devices(), ", "))
	for _, s := range summaries {
		fmt.Printf("  %-4s %d significant line(s), sha256 %s\n", s.Device, s.Lines, s.SHA256[:12])
	}
	fmt.Printf("wrote   %s\n", outPath)
	return exitOK
}

// sanitizeRevision makes a renderer revision safe for a file name and a change ID.
func sanitizeRevision(rev string) string {
	return strings.NewReplacer("+", "-", "/", "-", " ", "-").Replace(rev)
}
