// Package temporalwf runs the rollout engine as a Temporal workflow.
//
// The split is the point, and it is what makes the workflow history meaningful:
//
//   - workflow code is orchestration only. It is deterministic and replayable, so
//     it never touches a device, never reads a file, never sleeps on wall time and
//     never uses a random number.
//   - every device interaction is an activity. Snapshot, Apply, Restore, Sessions
//     and RIB all run in the worker process, and their results are recorded in the
//     workflow history.
//
// On replay (worker restart, or a Temporal server restart from the file-backed
// database) the workflow re-derives its decisions from those recorded results
// instead of re-running the changes against the fabric -- which is precisely the
// property the plan asks for: "kill a worker during rollout and resume without
// duplicate effects".
package temporalwf

import (
	"context"
	"errors"
	"fmt"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"github.com/juansanjose/virtual-datacenter/internal/devices"
	"github.com/juansanjose/virtual-datacenter/internal/events"
	"github.com/juansanjose/virtual-datacenter/internal/lease"
	rollout "github.com/juansanjose/virtual-datacenter/internal/workflow"
)

// TaskQueue is the queue the worker and the submitter must agree on.
const TaskQueue = "vdc-fabric-a"

// Activities is the worker-side implementation. It holds real drivers, so it must
// never be constructed inside workflow code.
type Activities struct {
	Devices map[string]devices.Device
	// Events is the durable event path. It may be nil: a rollout must not fail
	// because the event bus is unreachable, and PublishEvent reports what it did
	// either way.
	Events *events.Client
	// Intended is where captured intended state lives (empty means drift.DefaultDir).
	Intended string
	// Quarantine is where quarantine markers live (empty means drift.DefaultQuarantineDir).
	Quarantine string
	// LeaseDir is where device leases live (empty means lease.DefaultDir).
	LeaseDir string
}

// AcquireLeases takes the fabric's device leases for one rollout.
//
// This is the exclusion a deployment identity cannot provide: two *different* deployments of the same
// fabric have different IDs, so nothing else would stop them from interleaving configuration commands
// on one switch. The lease is taken before any device is read.
func (a *Activities) AcquireLeases(ctx context.Context, owner string, ttl time.Duration, devs []string) error {
	dir := a.LeaseDir
	if dir == "" {
		dir = lease.DefaultDir
	}
	got, err := lease.AcquireAll(dir, owner, ttl, devs, time.Now())
	if err != nil {
		// The refusal names the holder, which is the only useful form of "the fabric is busy".
		return err
	}
	expires := time.Time{}
	if len(got) > 0 {
		expires = got[0].Expires
	}
	activity.GetLogger(ctx).Info("took the fabric leases", "owner", owner, "devices", devs, "expires", expires.UTC().Format(time.RFC3339))
	return nil
}

// ReleaseLeases frees them. A failure here is reported rather than swallowed: a lease left behind
// stops the next deployment until its TTL expires, and that is worth knowing immediately.
func (a *Activities) ReleaseLeases(ctx context.Context, owner string, devs []string) error {
	dir := a.LeaseDir
	if dir == "" {
		dir = lease.DefaultDir
	}
	if err := lease.Release(dir, owner, devs); err != nil {
		return err
	}
	activity.GetLogger(ctx).Info("released the fabric leases", "owner", owner, "devices", devs)
	return nil
}

func (a *Activities) device(name string) (devices.Device, error) {
	d, ok := a.Devices[name]
	if !ok {
		// A worker can only drive devices it was started with. This is an error
		// rather than a fallback, because inventing a device would mean a rollout
		// acting on something the inventory never described.
		return nil, fmt.Errorf("device %q is not in this worker's inventory", name)
	}
	return d, nil
}

// Snapshot returns the device's running configuration.
func (a *Activities) Snapshot(ctx context.Context, name string) (string, error) {
	d, err := a.device(name)
	if err != nil {
		return "", err
	}
	return d.Snapshot(ctx)
}

// refusalType is the error type the Apply/Restore activities use for a device refusal, and the marker
// that brings devices.ErrRejected back across the wire.
//
// Why a marker at all: measured on 2026-11-04, the sentinel does NOT survive the activity boundary.
// The worker sends an error over Temporal, the client gets an ApplicationError, and `errors.Is(err,
// devices.ErrRejected)` is false there -- so the engine's "do not retry a deterministic refusal"
// branch never fired and a refused command was attempted three times. The unit test passed because it
// never leaves the process, which is exactly the kind of claim that has to be verified on the live
// path, not by the in-process test.
const refusalType = "device-rejected"

// unwrapRefusal restores the devices.ErrRejected sentinel after a trip through Temporal, so the
// rollout engine can keep its transport-agnostic rule (and internal/workflow keeps not knowing about
// Temporal).
func unwrapRefusal(err error) error {
	if err == nil {
		return nil
	}
	var appErr *temporal.ApplicationError
	if errors.As(err, &appErr) && appErr.Type() == refusalType {
		return fmt.Errorf("%w: %s", devices.ErrRejected, appErr.Message())
	}
	return err
}

// refusal turns a device refusal into an error Temporal marks as non-retryable, and marks it with the
// type that unwrapRefusal looks for. Anything else is returned untouched, so transport failures keep
// their retries in both layers.
func refusal(err error) error {
	if err == nil || !errors.Is(err, devices.ErrRejected) {
		return err
	}
	return temporal.NewNonRetryableApplicationError(err.Error(), refusalType, err)
}

// Apply pushes configuration commands to a device.
func (a *Activities) Apply(ctx context.Context, name string, commands []string) error {
	d, err := a.device(name)
	if err != nil {
		return err
	}
	return refusal(d.Apply(ctx, commands))
}

// Restore returns a device to a previously captured snapshot.
func (a *Activities) Restore(ctx context.Context, name, snapshot string) error {
	d, err := a.device(name)
	if err != nil {
		return err
	}
	return refusal(d.Restore(ctx, snapshot))
}

// Sessions reports the BGP sessions a device has.
func (a *Activities) Sessions(ctx context.Context, name string) ([]devices.BGPSession, error) {
	d, err := a.device(name)
	if err != nil {
		return nil, err
	}
	return d.Sessions(ctx)
}

// RIB reports the received BGP table as text lines.
func (a *Activities) RIB(ctx context.Context, name string) ([]string, error) {
	type ribber interface {
		RIB(ctx context.Context) ([]string, error)
	}
	d, err := a.device(name)
	if err != nil {
		return nil, err
	}
	r, ok := d.(ribber)
	if !ok {
		return nil, fmt.Errorf("device %q cannot report a RIB", name)
	}
	return r.RIB(ctx)
}

// PublishEvent stores an event on the durable event path.
//
// It is an activity because a workflow must not perform I/O. With no event client
// configured it reports that it did nothing instead of failing: the work's job is to
// change the fabric, and an unreachable event bus must not turn a successful change
// into a failed workflow.
func (a *Activities) PublishEvent(ctx context.Context, ev events.Event) (uint64, error) {
	if a.Events == nil {
		activity.GetLogger(ctx).Warn("no event client configured: rollout event not published", "eventId", ev.ID)
		return 0, nil
	}
	seq, err := a.Events.Publish(ev)
	if err != nil {
		return 0, err
	}
	activity.GetLogger(ctx).Info("published rollout event", "eventId", ev.ID, "sequence", seq, "outcome", ev.Outcome)
	return seq, nil
}

// activityDevice implements devices.Device by calling activities. It is used only
// from workflow code.
type activityDevice struct {
	ctx  workflow.Context
	name string
}

func (d activityDevice) Name() string { return d.name }

func (d activityDevice) Snapshot(_ context.Context) (string, error) {
	var out string
	err := workflow.ExecuteActivity(d.ctx, (*Activities).Snapshot, d.name).Get(d.ctx, &out)
	return out, err
}

func (d activityDevice) Apply(_ context.Context, commands []string) error {
	return unwrapRefusal(workflow.ExecuteActivity(d.ctx, (*Activities).Apply, d.name, commands).Get(d.ctx, nil))
}

func (d activityDevice) Restore(_ context.Context, snapshot string) error {
	return unwrapRefusal(workflow.ExecuteActivity(d.ctx, (*Activities).Restore, d.name, snapshot).Get(d.ctx, nil))
}

func (d activityDevice) Sessions(_ context.Context) ([]devices.BGPSession, error) {
	var out []devices.BGPSession
	err := workflow.ExecuteActivity(d.ctx, (*Activities).Sessions, d.name).Get(d.ctx, &out)
	return out, err
}

// RIB makes the activity-backed device satisfy the engine's ribber interface, so
// the bgp-rib-contains assertion works inside a workflow exactly as it does in
// the unit tests.
func (d activityDevice) RIB(_ context.Context) ([]string, error) {
	var out []string
	err := workflow.ExecuteActivity(d.ctx, (*Activities).RIB, d.name).Get(d.ctx, &out)
	return out, err
}

func (d activityDevice) Addresses(_ context.Context) (map[string]string, error) {
	// Not used by the rollout engine; kept so the interface stays satisfied
	// without pretending an activity exists that nothing calls.
	return map[string]string{}, nil
}

// RolloutRequest is what a submitter asks for. Device names, not drivers: the
// workflow must not be able to construct a device from anything but the worker's
// own inventory.
type RolloutRequest struct {
	Change       rollout.Change `json:"change"`
	Devices      []string       `json:"devices"`
	Canary       string         `json:"canary,omitempty"`
	MaxRetries   int            `json:"maxRetries,omitempty"`
	VerifyWindow time.Duration  `json:"verifyWindow,omitempty"`
	// LeaseTTL is how long this rollout may hold the fabric if it dies without releasing it.
	LeaseTTL time.Duration `json:"leaseTtl,omitempty"`
}

// RolloutResult is the engine's result plus the workflow's own identity, so the
// evidence trail can be tied back to a durable execution.
type RolloutResult struct {
	rollout.Result
	WorkflowID string `json:"workflowId"`
	RunID      string `json:"runId"`
}

// RolloutWorkflow runs one staged change.
//
// Outcome-as-data: a verification failure is returned inside the result, not as a
// workflow error. The rollout's job is to attempt a change and report exactly what
// happened, and a workflow that fails leaves its result payload hard to retrieve.
// Infrastructure problems (a device that cannot be reached at all) still fail the
// workflow, because those are not the change's outcome.
func RolloutWorkflow(ctx workflow.Context, req RolloutRequest) (RolloutResult, error) {
	ao := workflow.ActivityOptions{
		StartToCloseTimeout: 5 * time.Minute,
		// Retries live inside the engine so that every attempt appears in the
		// evidence trail; letting Temporal retry as well would double-count them.
		RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1},
	}
	ctx = workflow.WithActivityOptions(ctx, ao)

	info := workflow.GetInfo(ctx)
	devs := make([]devices.Device, 0, len(req.Devices))
	for _, name := range req.Devices {
		devs = append(devs, activityDevice{ctx: ctx, name: name})
	}

	window := req.VerifyWindow
	if window == 0 {
		window = 45 * time.Second
	}
	opts := []rollout.Option{
		rollout.WithMaxRetries(req.MaxRetries),
		rollout.WithVerifyWindow(window),
		// Deterministic clock and sleep: a replayed workflow must reconstruct the
		// same event timestamps and must not block on wall time. workflow.Sleep is
		// the durable timer; the engine's own context is purely advisory here.
		rollout.WithClock(func() time.Time { return workflow.Now(ctx) }),
		rollout.WithSleeper(func(_ context.Context, d time.Duration) { workflow.Sleep(ctx, d) }),
	}
	if req.Canary != "" {
		opts = append(opts, rollout.WithCanary(req.Canary))
	}
	e := rollout.New(devs, opts...)

	// One writer per device, taken before anything reads a device and released after the rollout.
	// Owner is the workflow ID, and it is stable across retries and replays, so a replayed workflow
	// recognises its own lease instead of finding the fabric busy with itself.
	owner := info.WorkflowExecution.ID
	leaseCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 1},
	})
	ttl := req.LeaseTTL
	if ttl == 0 {
		ttl = 15 * time.Minute
	}
	var res rollout.Result
	var err error
	if lerr := workflow.ExecuteActivity(leaseCtx, (*Activities).AcquireLeases, owner, ttl, req.Devices).Get(leaseCtx, nil); lerr != nil {
		// The fabric is somebody else's right now. Report it as the outcome of this attempt rather
		// than as an infrastructure failure: no device was read, and nothing needs cleaning up.
		res.Skipped = true
		res.Failures = []string{lerr.Error()}
	} else {
		res, err = e.Run(wfContext{ctx: ctx}, req.Change)
		// Released before the event is written: holding the fabric while publishing a log line would
		// keep the next deployment waiting for it.
		if rerr := workflow.ExecuteActivity(leaseCtx, (*Activities).ReleaseLeases, owner, req.Devices).Get(leaseCtx, nil); rerr != nil {
			res.Failures = append(res.Failures, "the fabric lease was not released: "+rerr.Error())
		}
	}
	out := RolloutResult{Result: res, WorkflowID: info.WorkflowExecution.ID, RunID: info.WorkflowExecution.RunID}

	// Report the outcome on the durable event path. Best effort by design, and
	// recorded: the trail says whether the event actually reached the bus.
	ev := events.NewRolloutCompleted(req.Change.ID, info.WorkflowExecution.ID, info.WorkflowExecution.RunID,
		res.Applied, res.RolledBack, res.Failures, workflow.Now(ctx))
	var seq uint64
	if perr := workflow.ExecuteActivity(ctx, (*Activities).PublishEvent, ev).Get(ctx, &seq); perr != nil {
		out.Failures = append(out.Failures, "rollout event not published: "+perr.Error())
	}

	if err != nil {
		// Validation failures are the caller's mistake: fail the workflow so it is
		// unmissable, and keep the trail in the payload.
		if isValidation(err) {
			return out, temporal.NewNonRetryableApplicationError(err.Error(), "validation", err)
		}
		// A verification failure is the change's outcome: return it as data.
		return out, nil
	}
	return out, nil
}

// wfContext adapts a Temporal workflow context to context.Context so that the
// rollout engine can be used unchanged inside a workflow.
//
// A workflow.Context is deliberately NOT a context.Context (its Done() returns a
// Temporal channel), so this adapter exists. The standard-context methods are inert
// on purpose: the engine only uses the context for cancellation checks, and
// cancellation of a workflow is handled by Temporal itself. All real I/O goes
// through activities, which receive the workflow context directly.
type wfContext struct{ ctx workflow.Context }

func (wfContext) Deadline() (time.Time, bool) { return time.Time{}, false }
func (wfContext) Done() <-chan struct{}       { return nil }
func (wfContext) Err() error                  { return nil }
func (wfContext) Value(any) any               { return nil }

// WorkflowIDFor is the durable idempotency key: one change ID, one workflow
// execution, enforced by Temporal rather than by a map in one process. A replayed
// merge event therefore cannot start a second rollout.
func WorkflowIDFor(changeID string) string { return "vdc-rollout:" + changeID }

func isValidation(err error) bool { return errors.Is(err, rollout.ErrValidation) }

// IsVerification reports whether an outcome was a verification failure, so a CLI
// can map it to its own exit code.
func IsVerification(err error) bool { return errors.Is(err, rollout.ErrVerification) }

// DuplicatePolicy rejects a second execution with the same workflow ID.
func DuplicatePolicy() enumspb.WorkflowIdReusePolicy {
	return enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE
}
