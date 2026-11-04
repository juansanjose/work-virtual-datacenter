package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/juansanjose/virtual-datacenter/internal/devices"
)

// sessionCmd prints the command list that would bring a device to an intended configuration.
//
// It exists so that nothing else has to re-implement the transform: which lines are significant,
// what has to be taken away, how the session is opened and closed, and in which block a removal
// has to be issued. `vtysh -f` taught this fabric that a session which reports success and changes
// nothing is the failure mode to fear, and two implementations of the transform would get there.
//
// The Python device adapter in network/ansible/device_ops.py uses this as its plan: it owns the
// SSH transport, and asks for the commands rather than deriving them.
//
// Usage:
//
//	vdc session --device s1 --intended /srv/vdc/intended/s1.conf
//	vdc session --device s1 --intended new.conf --current old.conf --json
func sessionCmd(args []string) int {
	fs := flag.NewFlagSet("session", flag.ContinueOnError)
	device := fs.String("device", "", "device name from the inventory (required)")
	intended := fs.String("intended", "", "file holding the intended configuration (required)")
	current := fs.String("current", "", "file holding the current configuration (default: read the device)")
	inv := fs.String("inventory", defaultInventory, "fabric inventory file")
	asJSON := fs.Bool("json", false, "emit JSON instead of one command per line")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	if *device == "" || *intended == "" {
		fmt.Fprintln(os.Stderr, "error: --device and --intended are required")
		return exitError
	}

	wantBytes, err := os.ReadFile(*intended)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: read intended %s: %v\n", *intended, err)
		return exitError
	}

	currentSource := *current
	var currentText string
	if currentSource != "" {
		b, err := os.ReadFile(currentSource)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: read current %s: %v\n", currentSource, err)
			return exitError
		}
		currentText = string(b)
	} else {
		_, devs, err := loadFabric(*inv)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return exitError
		}
		var target devices.Device
		for _, d := range devs {
			if d.Name() == *device {
				target = d
			}
		}
		if target == nil {
			fmt.Fprintf(os.Stderr, "error: device %q is not in %s\n", *device, *inv)
			return exitError
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		snap, err := target.Snapshot(ctx)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return exitError
		}
		currentText = snap
		currentSource = "the device"
	}

	cmds := devices.ApplySession(currentText, string(wantBytes))
	if len(cmds) == 0 {
		fmt.Fprintln(os.Stderr, "error: the intended configuration contains nothing to apply")
		return exitError
	}

	if *asJSON {
		payload := map[string]any{
			"device":   *device,
			"intended": *intended,
			"current":  currentSource,
			"commands": cmds,
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(payload); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return exitError
		}
		return exitOK
	}
	for _, c := range cmds {
		fmt.Println(c)
	}
	return exitOK
}
