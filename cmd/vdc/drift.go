package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/juansanjose/virtual-datacenter/internal/devices"
	"github.com/juansanjose/virtual-datacenter/internal/drift"
	"github.com/juansanjose/virtual-datacenter/internal/events"
)

func driftCmd(args []string) int {
	if len(args) == 0 {
		usage()
		return exitError
	}
	switch args[0] {
	case "capture":
		return driftCapture(args[1:])
	case "check":
		return driftCheck(args[1:])
	}
	usage()
	return exitError
}

// driftCapture records the current running configuration of every inventory node as
// the intended state. Intended is captured explicitly rather than assumed to be
// whatever the last rollout left behind: a drift check against an unknown baseline
// reports the baseline's own age as drift.
func driftCapture(args []string) int {
	fs := flag.NewFlagSet("drift capture", flag.ContinueOnError)
	inv := fs.String("inventory", defaultInventory, "fabric inventory file")
	dir := fs.String("dir", drift.DefaultDir, "where intended state is kept")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	_, devs, err := loadFabric(*inv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	for _, d := range devs {
		cfg, err := d.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return exitError
		}
		path, err := drift.Save(*dir, d.Name(), cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return exitError
		}
		lines := len(devices.SignificantLines(cfg))
		fmt.Printf("%-4s captured %d significant lines -> %s\n", d.Name(), lines, path)
	}
	return exitOK
}

// driftCheck compares running state with intended state and, with --publish, reports
// each drifted device on the durable event path.
func driftCheck(args []string) int {
	fs := flag.NewFlagSet("drift check", flag.ContinueOnError)
	inv := fs.String("inventory", defaultInventory, "fabric inventory file")
	dir := fs.String("dir", drift.DefaultDir, "where intended state is kept")
	addr := fs.String("nats", defaultNATSAddress, "NATS server URL")
	publish := fs.Bool("publish", false, "publish a vdc.drift.detected event per drifted device")
	asJSON := fs.Bool("json", false, "emit the findings as JSON")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	_, devs, err := loadFabric(*inv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}

	type finding struct {
		Device      string   `json:"device"`
		Differences []string `json:"differences"`
	}
	var findings []finding

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	for _, d := range devs {
		if !drift.Captured(*dir, d.Name()) {
			fmt.Fprintf(os.Stderr, "error: no intended state for %s; run 'vdc drift capture' first\n", d.Name())
			return exitError
		}
		intended, err := drift.Load(*dir, d.Name())
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return exitError
		}
		running, err := d.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return exitError
		}
		if diffs := drift.Differences(intended, running); len(diffs) > 0 {
			findings = append(findings, finding{Device: d.Name(), Differences: diffs})
		}
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(findings)
	} else if len(findings) == 0 {
		fmt.Println("no drift: running configuration matches intended on every inventory node")
	} else {
		for _, f := range findings {
			fmt.Printf("%s drifted:\n", f.Device)
			for _, line := range f.Differences {
				fmt.Printf("  %s\n", line)
			}
		}
	}

	if len(findings) == 0 {
		return exitOK
	}

	if *publish {
		c, err := events.Dial(*addr)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return exitError
		}
		defer c.Close()
		if err := c.EnsureStream(events.DefaultStreamOptions()); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return exitError
		}
		now := time.Now().UTC()
		for _, f := range findings {
			ev := events.NewDriftDetected(f.Device, f.Differences, now)
			seq, err := c.Publish(ev)
			if err != nil {
				fmt.Fprintf(os.Stderr, "error: publish drift for %s: %v\n", f.Device, err)
				return exitError
			}
			id, _ := ev.MessageID()
			fmt.Printf("published drift event for %s (stream sequence %d, dedupe key %s)\n", f.Device, seq, id)
		}
	}
	return exitVerify
}
