package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"

	"github.com/juansanjose/virtual-datacenter/internal/devices"
	"github.com/juansanjose/virtual-datacenter/internal/events"
	"github.com/juansanjose/virtual-datacenter/internal/temporalwf"
)

const defaultTemporalAddress = "127.0.0.1:7233"

// workerCmd runs the Temporal worker: it owns the device drivers, so it is the
// only process that touches the fabric.
func workerCmd(args []string) int {
	fs := flag.NewFlagSet("worker", flag.ContinueOnError)
	inv := fs.String("inventory", defaultInventory, "fabric inventory file")
	addr := fs.String("address", defaultTemporalAddress, "Temporal frontend")
	ns := fs.String("namespace", "default", "Temporal namespace")
	queue := fs.String("task-queue", temporalwf.TaskQueue, "task queue")
	natsAddr := fs.String("nats", defaultNATSAddress, "NATS URL for the durable event path (empty disables publishing)")
	if err := fs.Parse(args); err != nil {
		return exitError
	}

	fab, devs, err := loadFabric(*inv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	drivers := map[string]devices.Device{}
	for _, d := range devs {
		drivers[d.Name()] = d
	}

	c, err := client.Dial(client.Options{HostPort: *addr, Namespace: *ns})
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: cannot reach Temporal at %s: %v\n", *addr, err)
		return exitError
	}
	defer c.Close()

	w := worker.New(c, *queue, worker.Options{})
	w.RegisterWorkflow(temporalwf.RolloutWorkflow)
	w.RegisterWorkflow(temporalwf.RemediateDriftWorkflow)

	// The durable event path. A worker that cannot reach NATS still runs: the
	// rollout's job is to change the fabric, and PublishRolloutEvent reports that it
	// published nothing rather than failing a successful change.
	var evClient *events.Client
	if *natsAddr != "" {
		if ec, err := events.Dial(*natsAddr); err != nil {
			fmt.Fprintf(os.Stderr, "warning: %v; rollout events will NOT be published\n", err)
		} else if err := ec.EnsureStream(events.DefaultStreamOptions()); err != nil {
			fmt.Fprintf(os.Stderr, "warning: %v; rollout events will NOT be published\n", err)
			ec.Close()
		} else {
			evClient = ec
			defer ec.Close()
			fmt.Printf("worker: events -> %s stream=%s\n", *natsAddr, events.StreamName)
		}
	}
	w.RegisterActivity(&temporalwf.Activities{Devices: drivers, Events: evClient})

	fmt.Printf("worker: fabric=%s queue=%s temporal=%s devices=%v\n", fab.Name, *queue, *addr, fab.NodeNames())
	if err := w.Run(worker.InterruptCh()); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	return exitOK
}

// submitCmd starts the rollout as a Temporal workflow and waits for its result.
//
// The workflow ID is the change ID, with a reject-duplicate policy, so a replayed
// submit (a retried webhook, a re-run after a crash) returns the *existing*
// execution's outcome instead of starting a second rollout. That is the durable
// version of the engine's in-process idempotency.
func submitCmd(args []string) int {
	fs := flag.NewFlagSet("submit", flag.ContinueOnError)
	inv := fs.String("inventory", defaultInventory, "fabric inventory file")
	chPath := fs.String("change", "", "change file to roll out")
	canary := fs.String("canary", "", "device to try first (default: first step)")
	addr := fs.String("address", defaultTemporalAddress, "Temporal frontend")
	ns := fs.String("namespace", "default", "Temporal namespace")
	queue := fs.String("task-queue", temporalwf.TaskQueue, "task queue")
	window := fs.Duration("verify-window", 90*time.Second, "how long verification may keep re-checking")
	retries := fs.Int("max-retries", 2, "per-device apply retries")
	wait := fs.Duration("timeout", 20*time.Minute, "how long to wait for the workflow")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	if *chPath == "" {
		usage()
		return exitError
	}

	fab, _, err := loadFabric(*inv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	ch, err := loadChange(*chPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		// Validation failures (including a change that no longer matches the artifact it was
		// generated from) must exit 3, because a submission script needs to tell "this change
		// is not deployable" apart from "the deployment failed".
		return codeFor(err)
	}

	c, err := client.Dial(client.Options{HostPort: *addr, Namespace: *ns})
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: cannot reach Temporal at %s: %v\n", *addr, err)
		return exitError
	}
	defer c.Close()

	wfID := temporalwf.WorkflowIDFor(ch.ID)
	req := temporalwf.RolloutRequest{
		Change:       ch,
		Devices:      fab.NodeNames(),
		Canary:       *canary,
		MaxRetries:   *retries,
		VerifyWindow: *window,
	}
	res, existed, err := submitRollout(c, *queue, wfID, req, *wait)
	if existed {
		// Durable dedupe: report what the earlier execution did, and touch nothing.
		fmt.Printf("change %s already has a workflow (%s); not submitting again\n", ch.ID, wfID)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	fmt.Printf("workflow %s\nrun      %s\n\n", res.WorkflowID, res.RunID)
	fmt.Print(res.Summary())

	if len(res.Failures) == 0 {
		return exitOK
	}
	// Map the recorded outcome to an exit code without re-deriving it.
	joined := ""
	for _, f := range res.Failures {
		joined += f + " "
	}
	if containsAny(joined, "failed validation", "targets unknown device", "has no assertions") {
		return exitValidation
	}
	return exitVerify
}

// submitRollout submits the rollout for a change under a given workflow ID and waits for it.
//
// Shared by `vdc submit` and the merge-triggered entry point so the two cannot disagree about what a
// deployment is: the same workflow ID derivation, the same duplicate handling, the same reporting.
//
// alreadyExisted reports a replayed event or a retried submission: nothing was started, and the
// earlier execution's outcome is what came back.
func submitRollout(c client.Client, queue, wfID string, req temporalwf.RolloutRequest, wait time.Duration) (temporalwf.RolloutResult, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	opts := client.StartWorkflowOptions{
		ID:                                       wfID,
		TaskQueue:                                queue,
		WorkflowIDReusePolicy:                    temporalwf.DuplicatePolicy(),
		WorkflowExecutionErrorWhenAlreadyStarted: true,
	}
	run, err := c.ExecuteWorkflow(ctx, opts, temporalwf.RolloutWorkflow, req)
	existed := false
	if err != nil {
		var already *serviceerror.WorkflowExecutionAlreadyStarted
		if !errors.As(err, &already) {
			return temporalwf.RolloutResult{}, false, fmt.Errorf("cannot submit workflow: %w", err)
		}
		existed = true
		run = c.GetWorkflow(ctx, wfID, "")
	}
	var res temporalwf.RolloutResult
	if err := run.Get(ctx, &res); err != nil {
		// The partial result comes back with the error: a workflow that failed still recorded what
		// it managed to do, and that is what an operator needs to see.
		return res, existed, fmt.Errorf("workflow did not complete: %w", err)
	}
	return res, existed, nil
}

func containsAny(haystack string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}
