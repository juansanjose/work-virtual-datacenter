package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"

	"github.com/juansanjose/virtual-datacenter/internal/devices"
	"github.com/juansanjose/virtual-datacenter/internal/drift"
	"github.com/juansanjose/virtual-datacenter/internal/events"
	"github.com/juansanjose/virtual-datacenter/internal/temporalwf"
)

// reactCmd is the reaction worker: drift events arrive from JetStream and each one
// starts a bounded remediation workflow.
//
// The acknowledgement rule from docs/events.md is enforced here and it is the reason
// this command exists separately from the rollout worker: the event is acked only
// after the workflow start succeeded. If Temporal is unreachable the handler returns
// an error, the message is nacked and redelivered later. Losing a reaction is worse
// than handling one twice, and handling one twice is already prevented by the
// workflow ID being derived from the event's dedupe key.
func reactCmd(args []string) int {
	fs := flag.NewFlagSet("react", flag.ContinueOnError)
	addr := fs.String("address", defaultTemporalAddress, "Temporal frontend")
	ns := fs.String("namespace", "default", "Temporal namespace")
	queue := fs.String("task-queue", temporalwf.TaskQueue, "task queue")
	natsAddr := fs.String("nats", defaultNATSAddress, "NATS URL for the durable event path")
	durable := fs.String("durable", "vdc-remediator", "durable consumer name")
	max := fs.Int("max", 0, "stop after N events (0 = until the context ends)")
	idle := fs.Duration("idle-timeout", 0, "give up after this long with no events (0 = never)")
	maxAttempts := fs.Int("max-attempts", temporalwf.DefaultMaxRemediationAttempts, "bounded repair attempts per device")
	cooldown := fs.Duration("cooldown", temporalwf.DefaultRemediationCooldown, "wait between repair attempts")
	wait := fs.Duration("wait", 5*time.Second, "how long to wait for the next event")
	if err := fs.Parse(args); err != nil {
		return exitError
	}

	c, err := client.Dial(client.Options{HostPort: *addr, Namespace: *ns})
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: dial Temporal:", err)
		return exitError
	}
	defer c.Close()

	ec, err := events.Dial(*natsAddr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	defer ec.Close()
	if err := ec.EnsureStream(events.DefaultStreamOptions()); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}

	ctx := context.Background()
	if *idle > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *idle)
		defer cancel()
	}

	fmt.Printf("reacting to %s as durable consumer %q (attempts<=%d, cooldown=%s)\n",
		events.SubjectDriftDetected, *durable, *maxAttempts, *cooldown)

	// Runs started by this invocation. The handler acknowledges on handoff, and the
	// outcome is reported afterwards, deliberately outside the ack path.
	//
	// Measured: waiting for the workflow result inside the handler tied the
	// acknowledgement to the whole remediation, so a slow-but-healthy repair (device
	// down, workflow sleeping between attempts) exceeded the consumer's context,
	// nacked a message whose workflow was running fine, and redelivered it. Redelivery
	// is then harmless -- the workflow ID already exists -- but the ack was being held
	// hostage by the wrong event.
	var started []client.WorkflowRun

	handled, err := ec.Consume(ctx, events.ConsumeOptions{
		Durable: *durable,
		Subject: events.SubjectDriftDetected,
		Max:     *max,
		Wait:    *wait,
	}, func(hctx context.Context, ev events.Event) error {
		if ev.Kind != events.KindDriftDetected {
			// The filter subject should prevent this; acking is the right no-op.
			return nil
		}
		key, err := ev.MessageID()
		if err != nil {
			return fmt.Errorf("drift event without a dedupe key: %w", err)
		}
		wfID := temporalwf.RemediationWorkflowIDFor(ev.Device, key)

		// Ask whether this reaction already exists, explicitly.
		//
		// Measured on 2026-11-04: with WorkflowIDReusePolicy REJECT_DUPLICATE the SDK
		// did NOT return WorkflowExecutionAlreadyStarted for an observation that had
		// already been handled. It returned a handle bound to the FIRST execution
		// (same run ID), so the duplicate was correctly not started, but this code
		// printed "started ..." and the idempotency looked accidental. Describing the
		// workflow makes the decision visible and independent of that behaviour; the
		// reuse policy stays as the second line of defence.
		desc, derr := c.DescribeWorkflowExecution(hctx, wfID, "")
		switch {
		case derr == nil && desc.GetWorkflowExecutionInfo() != nil:
			fmt.Printf("%s: reaction %s already exists (%s), no second remediation\n",
				ev.Device, wfID, desc.GetWorkflowExecutionInfo().GetStatus())
			return nil // ack: the reaction already happened
		case derr != nil:
			var notFound *serviceerror.NotFound
			if !errors.As(derr, &notFound) {
				return fmt.Errorf("describe reaction %s: %w", wfID, derr)
			}
		}

		req := temporalwf.RemediateRequest{
			Device:      ev.Device,
			Differences: strings.Split(ev.Detail, " | "),
			DedupeKey:   key,
			DetectedAt:  ev.At,
			MaxAttempts: *maxAttempts,
			Cooldown:    *cooldown,
		}
		run, err := c.ExecuteWorkflow(hctx, client.StartWorkflowOptions{
			ID:                    wfID,
			TaskQueue:             *queue,
			WorkflowIDReusePolicy: enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
		}, temporalwf.RemediateDriftWorkflow, req)
		if err != nil {
			var already *serviceerror.WorkflowExecutionAlreadyStarted
			if errors.As(err, &already) {
				fmt.Printf("%s: reaction %s already exists, no second remediation\n", ev.Device, wfID)
				return nil // the reaction already happened: ack, do not repeat it
			}
			return fmt.Errorf("start remediation for %s: %w", ev.Device, err)
		}
		fmt.Printf("%s: started %s run %s\n", ev.Device, wfID, run.GetRunID())
		started = append(started, run)
		return nil // acked: the handoff is durable, the workflow owns the rest
	})
	fmt.Printf("handled %d event(s)\n", handled)

	// Report what the workflows did. This happens after the acknowledgements, so a
	// slow remediation can no longer turn into a redelivered event.
	for _, run := range started {
		var out temporalwf.RemediateResult
		rctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		if gerr := run.Get(rctx, &out); gerr != nil {
			cancel()
			fmt.Printf("%s: outcome unknown: %v\n", run.GetID(), gerr)
			continue
		}
		cancel()
		fmt.Printf("%s: outcome=%s attempts=%d\n", out.Device, out.Outcome, out.Attempts)
		for _, n := range out.Notes {
			fmt.Printf("  - %s\n", n)
		}
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	return exitOK
}

// remediateCmd starts the remediation workflow for one device by hand.
//
// It exists because of a measured interaction between two behaviours that are each
// correct on their own:
//
//   - the drift event's dedupe key is derived from the observation, so a periodic
//     check that keeps seeing the same drift publishes ONE event, not one per run;
//   - a device that fails remediation is quarantined, and the remedy is for a human to
//     fix the cause and clear the quarantine.
//
// After that clear, the device is still drifting in exactly the same way, so the same
// key deduplicates the event and the automatic path cannot restart the remediation.
// This is the operator's explicit way through: it takes the drift as it is now and
// starts a fresh execution, deliberately not deduplicated.
func remediateCmd(args []string) int {
	fs := flag.NewFlagSet("remediate", flag.ContinueOnError)
	device := fs.String("device", "", "device to remediate now (required)")
	inv := fs.String("inventory", defaultInventory, "fabric inventory file")
	addr := fs.String("address", defaultTemporalAddress, "Temporal frontend")
	ns := fs.String("namespace", "default", "Temporal namespace")
	queue := fs.String("task-queue", temporalwf.TaskQueue, "task queue")
	maxAttempts := fs.Int("max-attempts", temporalwf.DefaultMaxRemediationAttempts, "bounded repair attempts")
	cooldown := fs.Duration("cooldown", temporalwf.DefaultRemediationCooldown, "wait between repair attempts")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	if *device == "" {
		fmt.Fprintln(os.Stderr, "error: --device is required")
		return exitError
	}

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
		fmt.Fprintf(os.Stderr, "error: device %q is not in this inventory\n", *device)
		return exitError
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	intended, err := drift.Load(drift.DefaultDir, *device)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	running, err := target.Snapshot(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	diffs := drift.Differences(intended, running)
	if len(diffs) == 0 {
		fmt.Printf("%s: no drift, nothing to remediate\n", *device)
		return exitOK
	}
	fmt.Printf("%s: remediating %d difference(s):\n", *device, len(diffs))
	for _, d := range diffs {
		fmt.Printf("  %s\n", d)
	}

	c, err := client.Dial(client.Options{HostPort: *addr, Namespace: *ns})
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: dial Temporal:", err)
		return exitError
	}
	defer c.Close()

	// A time-based key on purpose: a manual action is not an observation, and must not
	// be silently deduplicated against the observation that already failed.
	key := "manual:" + *device + ":" + time.Now().UTC().Format(time.RFC3339Nano)
	req := temporalwf.RemediateRequest{
		Device:      *device,
		Differences: diffs,
		DedupeKey:   key,
		DetectedAt:  time.Now().UTC(),
		MaxAttempts: *maxAttempts,
		Cooldown:    *cooldown,
	}
	run, err := c.ExecuteWorkflow(context.Background(), client.StartWorkflowOptions{
		ID:                    temporalwf.RemediationWorkflowIDFor(*device, key),
		TaskQueue:             *queue,
		WorkflowIDReusePolicy: enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
	}, temporalwf.RemediateDriftWorkflow, req)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: start remediation:", err)
		return exitError
	}
	fmt.Printf("started %s run %s\n", run.GetID(), run.GetRunID())
	rctx, rcancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer rcancel()
	var out temporalwf.RemediateResult
	if err := run.Get(rctx, &out); err != nil {
		fmt.Fprintf(os.Stderr, "error: remediation failed: %v\n", err)
		return exitError
	}
	fmt.Printf("outcome=%s attempts=%d\n", out.Outcome, out.Attempts)
	for _, n := range out.Notes {
		fmt.Printf("  - %s\n", n)
	}
	if out.Outcome != "repaired" && out.Outcome != "already-clean" {
		return exitVerify
	}
	return exitOK
}

// quarantineCmd is the operator's return-to-service path. Automatic remediation
// stays off for a device until a human decides it is worth retrying.
func quarantineCmd(args []string) int {
	if len(args) == 0 {
		usage()
		return exitError
	}
	sub := args[0]
	fs := flag.NewFlagSet("quarantine "+sub, flag.ContinueOnError)
	dir := fs.String("dir", drift.DefaultQuarantineDir, "quarantine marker directory")
	device := fs.String("device", "", "device to return to service (clear only)")
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}

	switch sub {
	case "list":
		entries, err := os.ReadDir(*dir)
		if err != nil {
			if os.IsNotExist(err) {
				fmt.Println("no devices quarantined")
				return exitOK
			}
			fmt.Fprintln(os.Stderr, "error:", err)
			return exitError
		}
		n := 0
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(*dir, e.Name()))
			if err != nil {
				fmt.Fprintf(os.Stderr, "error: %v\n", err)
				return exitError
			}
			fmt.Printf("%s: %s\n", strings.TrimSuffix(e.Name(), ".json"), strings.TrimSpace(string(b)))
			n++
		}
		if n == 0 {
			fmt.Println("no devices quarantined")
		}
		return exitOK
	case "clear":
		if *device == "" {
			fmt.Fprintln(os.Stderr, "error: --device is required")
			return exitError
		}
		path := filepath.Join(*dir, *device+".json")
		if err := os.Remove(path); err != nil {
			if os.IsNotExist(err) {
				fmt.Printf("%s was not quarantined\n", *device)
				return exitOK
			}
			fmt.Fprintln(os.Stderr, "error:", err)
			return exitError
		}
		fmt.Printf("%s returned to service (marker %s removed)\n", *device, path)
		fmt.Printf("automatic remediation stays off until an observation arrives; if the device is\n")
		fmt.Printf("still drifting, the same observation deduplicates against the event that already\n")
		fmt.Printf("failed, so start it by hand:\n  ./bin/vdc remediate --device %s\n", *device)
		return exitOK
	}
	usage()
	return exitError
}
