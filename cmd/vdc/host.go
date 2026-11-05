package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/juansanjose/virtual-datacenter/internal/hostlifecycle"
	"github.com/juansanjose/virtual-datacenter/internal/redfish"
)

// hostCmd is the operator surface of the host lifecycle: the same state machine the acceptance drives, with
// no second implementation behind a different name.
//
//	vdc host add bm-01 [-notes "..."]
//	vdc host list
//	vdc host get bm-01
//	vdc host transition bm-01 ready [-reason "..."] [-expect-version N]
//	vdc host health bm-01

// splitFlags separates positional arguments from flags.
//
// Go's flag package stops at the first non-flag argument, so `vdc host transition bm-01 ready
// -expect-version 4` would parse zero flags and silently ignore the version -- which is exactly how the
// acceptance run first "succeeded" at applying a transition it should have refused. Accepting the natural
// ordering is the fix; requiring callers to put flags first would be a trap for the next person.
func splitFlags(args []string, valueFlags ...string) (positional, flags []string) {
	takesValue := map[string]bool{}
	for _, f := range valueFlags {
		takesValue[f] = true
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if len(a) > 0 && a[0] == '-' {
			flags = append(flags, a)
			if takesValue[a] && i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
			continue
		}
		positional = append(positional, a)
	}
	return positional, flags
}

func hostCmd(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, "usage: vdc host <add|list|get|transition|health> ...\n")
		return 2
	}
	switch args[0] {
	case "add":
		return hostAdd(args[1:])
	case "list":
		return hostList(args[1:])
	case "get":
		return hostGet(args[1:])
	case "transition":
		return hostTransition(args[1:])
	case "health":
		return hostHealth(args[1:])
	}
	fmt.Fprintf(os.Stderr, "unknown host subcommand %q\n", args[0])
	return 2
}

func hostStore() *hostlifecycle.Store {
	path := os.Getenv("VDC_HOST_STORE")
	if path == "" {
		path = "/srv/vdc/virtual-baremetal/hosts.json"
	}
	return &hostlifecycle.Store{Path: path}
}

// hostMachine wires the state machine to the KubeVirt driver, so a transition that powers a host on is the
// same call the Redfish endpoint would make.
func hostMachine(ns string) (*hostlifecycle.Machine, error) {
	kube, dyn, err := inferenceClients()
	if err != nil {
		return nil, err
	}
	return &hostlifecycle.Machine{
		Store: hostStore(),
		Driver: &redfish.KubeVirt{
			Dynamic: dyn, Kube: kube, Namespace: ns, Timeout: 120 * time.Second,
		},
	}, nil
}

func hostAdd(args []string) int {
	fs := flag.NewFlagSet("host add", flag.ContinueOnError)
	notes := fs.String("notes", "", "free-form note about the host")
	pos, flagArgs := splitFlags(args, "-notes")
	if err := fs.Parse(flagArgs); err != nil {
		return 2
	}
	if len(pos) < 1 {
		fmt.Fprintln(os.Stderr, "usage: vdc host add <id> [-notes ...]")
		return 2
	}
	h, err := hostStore().Add(pos[0], *notes)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	fmt.Printf("added %s in state %s (version %d)\n", h.ID, h.State, h.Version)
	return 0
}

func hostList(args []string) int {
	hosts, err := hostStore().List()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	if len(hosts) == 0 {
		fmt.Println("no hosts; add one with: vdc host add <id>")
		return 0
	}
	fmt.Printf("%-10s %-15s %-8s %-6s %-8s %s\n", "ID", "STATE", "VERSION", "POWER", "HEALTH", "LAST TRANSITION")
	for _, h := range hosts {
		last := "-"
		if len(h.History) > 0 {
			last = h.History[len(h.History)-1].Reason
			if last == "" {
				last = string(h.History[len(h.History)-1].To)
			}
		}
		health := "false"
		if h.Health.OK {
			health = "true"
		}
		fmt.Printf("%-10s %-15s %-8d %-6s %-8s %s\n", h.ID, h.State, h.Version, h.Power, health, last)
	}
	return 0
}

func hostGet(args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "usage: vdc host get <id>")
		return 2
	}
	h, err := hostStore().Get(args[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	fmt.Printf("%s  state %s  version %d  power %s\n", h.ID, h.State, h.Version, h.Power)
	fmt.Printf("  health: %v (%s) at %s\n", h.Health.OK, h.Health.Detail, h.Health.At.Format(time.RFC3339))
	if h.Notes != "" {
		fmt.Printf("  notes: %s\n", h.Notes)
	}
	fmt.Println("  history:")
	for _, tr := range h.History {
		from := string(tr.From)
		if from == "" {
			from = "-"
		}
		fmt.Printf("    v%-3d %s  %-13s -> %-13s %s\n", tr.Generation, tr.At.Format("15:04:05"), from, tr.To, tr.Reason)
	}
	return 0
}

func hostTransition(args []string) int {
	fs := flag.NewFlagSet("host transition", flag.ContinueOnError)
	reason := fs.String("reason", "", "why the host is moving")
	expect := fs.Int64("expect-version", 0, "refuse if the host is not at this version")
	ns := fs.String("namespace", "virtual-baremetal", "namespace holding the guest")
	pos, flagArgs := splitFlags(args, "-reason", "-expect-version", "-namespace")
	if err := fs.Parse(flagArgs); err != nil {
		return 2
	}
	if len(pos) < 2 {
		fmt.Fprintln(os.Stderr, "usage: vdc host transition <id> <state> [-reason ...] [-expect-version N]")
		return 2
	}
	id, target := pos[0], hostlifecycle.State(strings.ToLower(pos[1]))

	m, err := hostMachine(*ns)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cluster access: %v\n", err)
		return 1
	}
	h, err := m.Transition(context.Background(), id, target, *reason, *expect)
	if err != nil {
		// A failed health validation is a finding about the host, so it exits 3: distinguishable from a bad
		// argument (2) and from a cluster problem (1), which is what a script needs to branch on.
		var healthErr hostlifecycle.ErrHealthFailed
		if ok := asErr(err, &healthErr); ok {
			fmt.Fprintf(os.Stderr, "%s is now %s: %v\n", id, h.State, err)
			return 3
		}
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	fmt.Printf("%s -> %s (version %d, power %s, health %v)\n", id, h.State, h.Version, h.Power, h.Health.OK)
	return 0
}

func hostHealth(args []string) int {
	fs := flag.NewFlagSet("host health", flag.ContinueOnError)
	ns := fs.String("namespace", "virtual-baremetal", "namespace holding the guest")
	pos, flagArgs := splitFlags(args, "-namespace")
	if err := fs.Parse(flagArgs); err != nil {
		return 2
	}
	if len(pos) < 1 {
		fmt.Fprintln(os.Stderr, "usage: vdc host health <id>")
		return 2
	}
	m, err := hostMachine(*ns)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cluster access: %v\n", err)
		return 1
	}
	h, err := m.CheckHealth(context.Background(), pos[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	fmt.Printf("%s health %v: %s\n", h.ID, h.Health.OK, h.Health.Detail)
	if !h.Health.OK {
		return 3
	}
	return 0
}

// asErr is errors.As without importing errors twice under different names in this file.
func asErr(err error, target *hostlifecycle.ErrHealthFailed) bool {
	e, ok := err.(hostlifecycle.ErrHealthFailed)
	if ok {
		*target = e
	}
	return ok
}
