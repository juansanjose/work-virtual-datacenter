// Package drift compares a device's running configuration with the configuration
// that was captured as intended.
//
// Intended state is captured explicitly ("what the fabric should look like now")
// rather than assumed to be whatever the last rollout left behind, and the
// comparison uses the same significance rule as the restore verification in
// internal/devices: blank lines, comments, the trailing "end" and vtysh's banner
// are not drift. Two rules that disagree would make every check noise.
package drift

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/juansanjose/virtual-datacenter/internal/devices"
)

// DefaultDir is where intended configuration is kept: the lab state dataset on the
// Proxmox storage pool, so a drift check survives a reboot and is snapshotted with
// the rest of the lab.
const DefaultDir = "/srv/vdc/intended"

// DefaultQuarantineDir is where devices that failed remediation repeatedly are
// marked. It lives next to the intended state so both are snapshotted together.
const DefaultQuarantineDir = "/srv/vdc/quarantine"

// Differences returns the lines that differ, prefixed by which side they are on.
// An empty result means the device matches what was declared intended.
func Differences(intended, running string) []string {
	want := map[string]bool{}
	for _, l := range devices.SignificantLines(intended) {
		want[l] = true
	}
	got := map[string]bool{}
	for _, l := range devices.SignificantLines(running) {
		got[l] = true
	}
	var out []string
	for l := range want {
		if !got[l] {
			out = append(out, "missing: "+l)
		}
	}
	for l := range got {
		if !want[l] {
			out = append(out, "unexpected: "+l)
		}
	}
	sort.Strings(out)
	return out
}

// Path is where a device's intended configuration lives. Device names come from the
// inventory, but they are sanitised anyway so a stray name cannot escape the
// directory.
func Path(dir, device string) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		default:
			return '_'
		}
	}, device)
	return filepath.Join(dir, safe+".conf")
}

// Save records the intended configuration for a device.
func Save(dir, device, cfg string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create intended-state dir %s: %w", dir, err)
	}
	path := Path(dir, device)
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		return "", fmt.Errorf("write intended state for %s: %w", device, err)
	}
	return path, nil
}

// Load reads the intended configuration for a device.
func Load(dir, device string) (string, error) {
	b, err := os.ReadFile(Path(dir, device))
	if err != nil {
		return "", fmt.Errorf("read intended state for %s: %w", device, err)
	}
	return string(b), nil
}

// Captured reports whether intended state exists for a device.
func Captured(dir, device string) bool {
	_, err := os.Stat(Path(dir, device))
	return err == nil
}
