// Command vdc is the lab's Go entry point.
//
// It reads the fabric inventory, reports the live state of the devices, and runs
// a staged change with verification and rollback. It is deliberately small: the
// interesting logic lives in internal/, where it is tested, and this file only
// wires flags to it.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/juansanjose/virtual-datacenter/internal/devices"
	"github.com/juansanjose/virtual-datacenter/internal/inventory"
	"github.com/juansanjose/virtual-datacenter/internal/workflow"
)

const defaultInventory = "inventory/fabric-a.yaml"

// Exit codes are part of the CLI contract, because a rollout is usually driven by
// something that is not a human.
const (
	exitOK         = 0
	exitError      = 1
	exitVerify     = 2
	exitValidation = 3
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func usage() {
	fmt.Fprint(os.Stderr, `vdc - virtual datacenter CLI

usage:
  # the fabric as it is, and a change run against it
  vdc fabric status [--inventory FILE]
  vdc verify        --change FILE [--inventory FILE]
  vdc rollout       --change FILE [--inventory FILE] [--canary DEVICE]
                    [--dry-run] [--json] [--max-retries N]
  vdc session       --device DEVICE [--inventory FILE]   # one configuration session

  # rendered artifacts, and the change they imply
  vdc change-from-artifact [--manifest FILE] [--inventory FILE] [--out FILE]

  # durable orchestration (Temporal). The worker owns the device drivers; a change
  # becomes a workflow whose ID is the change ID, so a replayed submit returns the
  # earlier execution's outcome instead of starting a second rollout.
  vdc worker        [--inventory FILE] [--address HOST:PORT] [--task-queue Q]
  vdc submit        --change FILE [--inventory FILE] [--canary DEVICE]
                    [--verify-window DUR] [--timeout DUR]

  # the merge-triggered entry point: authenticate, decide, pin the artifacts to the
  # commit, check the baseline, then deploy under the deployment identity
  vdc deploy        --event FILE [--signature-file FILE] [--secret-file FILE]
                    [--dry-run] [--json] [--allow-drift]

  # who may write to a device right now (a rollout takes these itself)
  vdc lock          list|take|release [--device DEVICE] [--owner WHO] [--ttl DUR]

  # drift between the devices and the intended state
  vdc drift         check|capture [--device DEVICE] [--inventory FILE]

  # the durable event path
  vdc events        tail [--subject SUBJECT]
  vdc react         [--max N] [--max-attempts N] [--cooldown DUR]
  vdc quarantine    list|show|clear [--device DEVICE]
  vdc remediate     --device DEVICE [--inventory FILE]

exit codes: 0 ok, 1 error, 2 verification failed, 3 refused (validation, policy or a held lease)
`)
}

func run(args []string) int {
	if len(args) == 0 {
		usage()
		return exitError
	}
	switch args[0] {
	case "agents":
		return agentsCmd(args[1:])
	case "fabric":
		if len(args) > 1 && args[1] == "status" {
			return fabricStatus(args[2:])
		}
		usage()
		return exitError
	case "verify":
		return verifyOnly(args[1:])
	case "rollout":
		return rollout(args[1:])
	case "worker":
		return workerCmd(args[1:])
	case "submit":
		return submitCmd(args[1:])
	case "events":
		return eventsTail(args[1:])
	case "react":
		return reactCmd(args[1:])
	case "remediate":
		return remediateCmd(args[1:])
	case "quarantine":
		return quarantineCmd(args[1:])
	case "drift":
		return driftCmd(args[1:])
	case "change-from-artifact":
		return changeFromArtifactCmd(args[1:])
	case "session":
		return sessionCmd(args[1:])
	case "host":
		return hostCmd(args[1:])
	case "redfish":
		return redfishCmd(args[1:])
	case "inference":
		return inferenceCmd(args[1:])
	case "deploy":
		return deployCmd(args[1:])
	case "lock":
		return lockCmd(args[1:])
	case "help", "-h", "--help":
		usage()
		return exitOK
	}
	usage()
	return exitError
}

func codeFor(err error) int {
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, workflow.ErrValidation):
		return exitValidation
	case errors.Is(err, workflow.ErrVerification):
		return exitVerify
	default:
		return exitError
	}
}

// loadFabric builds one driver per inventory node. The inventory is the only
// source of device identity; nothing is constructed that is not in the file.
func loadFabric(path string) (*inventory.Fabric, []devices.Device, error) {
	fab, err := inventory.Load(path)
	if err != nil {
		return nil, nil, err
	}
	devs := make([]devices.Device, 0, len(fab.Nodes))
	for _, n := range fab.Nodes {
		devs = append(devs, devices.NewSonic(n.Name, n.Container))
	}
	return fab, devs, nil
}

func loadChange(path string) (workflow.Change, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return workflow.Change{}, fmt.Errorf("read change %s: %w", path, err)
	}
	var ch workflow.Change
	if err := yaml.Unmarshal(raw, &ch); err != nil {
		return workflow.Change{}, fmt.Errorf("parse change %s: %w", path, err)
	}
	// A change generated from a rendered artifact is checked against that artifact here,
	// where both the rollout and the submit path pass through: a change that claims to come
	// from a reviewed artifact must not run if the artifact no longer matches. The failure is
	// reported as a validation failure (exit 3) because that is what it is -- the change, as
	// written, does not describe anything that can be deployed.
	if err := workflow.VerifyProvenance(ch); err != nil {
		return workflow.Change{}, fmt.Errorf("%w: %v", workflow.ErrValidation, err)
	}
	return ch, nil
}

func fabricStatus(args []string) int {
	fs := flag.NewFlagSet("fabric status", flag.ContinueOnError)
	inv := fs.String("inventory", defaultInventory, "fabric inventory file")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	fab, devs, err := loadFabric(*inv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	fmt.Printf("fabric %s (provider %s, management %s)\n", fab.Name, fab.Provider, fab.Management)
	bad := false
	for _, d := range devs {
		node, _ := fab.Node(d.Name())
		fmt.Printf("\n%s  asn=%d router-id=%s container=%s\n", d.Name(), node.ASN, node.RouterID, node.Container)

		addrs, err := d.Addresses(ctx)
		if err != nil {
			fmt.Printf("  addresses: ERROR %v\n", err)
			bad = true
		} else {
			for iface, a := range addrs {
				fmt.Printf("  address  %-12s %s\n", iface, a)
			}
		}

		sessions, err := d.Sessions(ctx)
		if err != nil {
			fmt.Printf("  sessions: ERROR %v\n", err)
			bad = true
		}
		for _, s := range sessions {
			mark := "ok"
			if s.State != "Established" || s.PrefixesRcvd == 0 {
				mark = "ATTENTION"
				bad = true
			}
			fmt.Printf("  session  peer=%-16s state=%-12s rcvd=%-4d sent=%-4d %s\n",
				s.Peer, s.State, s.PrefixesRcvd, s.PrefixesSent, mark)
		}

		type ribber interface {
			Displayed(ctx context.Context) (int, int, error)
		}
		if r, ok := d.(ribber); ok {
			routes, paths, err := r.Displayed(ctx)
			if err != nil {
				fmt.Printf("  rib: ERROR %v\n", err)
				bad = true
			} else {
				fmt.Printf("  rib      %d routes and %d total paths\n", routes, paths)
			}
		}
	}
	if bad {
		return exitVerify
	}
	return exitOK
}

func verifyOnly(args []string) int {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	inv := fs.String("inventory", defaultInventory, "fabric inventory file")
	chPath := fs.String("change", "", "change file to check")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	if *chPath == "" {
		usage()
		return exitError
	}
	_, devs, err := loadFabric(*inv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	ch, err := loadChange(*chPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		// Through codeFor: a change that does not match the artifact it was generated from
		// is a validation failure (exit 3), not a generic error, and callers script on it.
		return codeFor(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	e := workflow.New(devs)
	if err := e.ValidateChange(ch); err != nil {
		fmt.Fprintln(os.Stderr, "validation:", err)
		return exitValidation
	}
	failures := e.Verify(ctx, ch)
	if len(failures) == 0 {
		fmt.Printf("change %s: all %d assertion(s) hold\n", ch.ID, len(ch.Assertions))
		return exitOK
	}
	fmt.Printf("change %s: %d assertion(s) failed\n", ch.ID, len(failures))
	for _, f := range failures {
		fmt.Println("  -", f)
	}
	return exitVerify
}

func rollout(args []string) int {
	fs := flag.NewFlagSet("rollout", flag.ContinueOnError)
	inv := fs.String("inventory", defaultInventory, "fabric inventory file")
	chPath := fs.String("change", "", "change file to roll out")
	canary := fs.String("canary", "", "device to try first (default: first step)")
	dryRun := fs.Bool("dry-run", false, "validate and verify only; change nothing")
	asJSON := fs.Bool("json", false, "emit the result as JSON")
	retries := fs.Int("max-retries", 2, "per-device apply retries")
	window := fs.Duration("verify-window", 45*time.Second, "how long verification may keep re-checking (BGP needs a moment to converge)")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	if *chPath == "" {
		usage()
		return exitError
	}
	_, devs, err := loadFabric(*inv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	ch, err := loadChange(*chPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		// Through codeFor: a change that does not match the artifact it was generated from
		// is a validation failure (exit 3), not a generic error, and callers script on it.
		return codeFor(err)
	}

	opts := []workflow.Option{workflow.WithMaxRetries(*retries), workflow.WithVerifyWindow(*window)}
	if *canary != "" {
		opts = append(opts, workflow.WithCanary(*canary))
	}
	e := workflow.New(devs, opts...)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	if *dryRun {
		if err := e.ValidateChange(ch); err != nil {
			fmt.Fprintln(os.Stderr, "validation:", err)
			return exitValidation
		}
		fmt.Printf("change %s: validation passed (dry run, nothing applied)\n", ch.ID)
		return codeFor(nil)
	}

	res, err := e.Run(ctx, ch)
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(struct {
			workflow.Result
			Error string `json:"error,omitempty"`
		}{Result: res, Error: errString(err)})
	} else {
		fmt.Print(res.Summary())
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
		}
	}
	return codeFor(err)
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
