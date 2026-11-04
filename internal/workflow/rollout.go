// Package workflow implements the staged rollout the plan describes:
//
//	validate -> snapshot -> canary -> verify -> staged rollout -> final verification
//
// with a rollback that restores the last known-good configuration of every device
// it touched, and with two properties that are asserted rather than assumed:
//
//   - a failed canary stops the rollout. No later stage runs.
//   - a replayed change is not applied twice (idempotency key per change ID).
//
// The engine drives devices.Device, so the same logic runs against a fake in tests
// and against the live SONiC fabric in the lab.
package workflow

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/juansanjose/virtual-datacenter/internal/devices"
)

// Stage names every step the engine can be in. The event log is the evidence that
// a later stage did not run after a failure.
type Stage string

const (
	StageValidate     Stage = "validate"
	StageSnapshot     Stage = "snapshot"
	StageCanary       Stage = "canary"
	StageCanaryVerify Stage = "canary-verify"
	StageStaged       Stage = "staged"
	StageFinalVerify  Stage = "final-verify"
	StageRollback     Stage = "rollback"
	StageDone         Stage = "done"
	StageFailed       Stage = "failed"
)

// Step is one device's configuration change.
//
// A step carries either an explicit command list or a whole configuration. The configuration
// form is what a change generated from a rendered artifact uses, and it is the one that lets
// the engine work out what has to be taken away as well as what has to be added: a command
// list says what to do, a configuration says what the device should BE.
type Step struct {
	Device   string   `yaml:"device" json:"device"`
	Commands []string `yaml:"commands,omitempty" json:"commands,omitempty"`
	Config   string   `yaml:"config,omitempty" json:"config,omitempty"`
}

// Assertion is a check that the change actually took effect somewhere.
type Assertion struct {
	Device string `yaml:"device" json:"device"`
	Kind   string `yaml:"kind"   json:"kind"`
	Peer   string `yaml:"peer"   json:"peer,omitempty"`
	Prefix string `yaml:"prefix" json:"prefix,omitempty"`
}

// Change is the unit of work: what to configure, and what must be true afterwards.
type Change struct {
	ID          string      `yaml:"id"                    json:"id"`
	Description string      `yaml:"description,omitempty" json:"description,omitempty"`
	Steps       []Step      `yaml:"steps"                 json:"steps"`
	Assertions  []Assertion `yaml:"assertions"            json:"assertions"`
	// RollbackAssertions describe the state that must hold again after a rollback.
	// They are deliberately separate from Assertions: Assertions describe the goal
	// that was abandoned, so they are NOT expected to hold after a rollback. With
	// no rollback assertions the engine can only promise that the configuration was
	// restored, not that the network is serviceable again -- and on this fabric
	// BGP needed about 90 seconds after a restore to come back, which is exactly
	// the window in which "rolled back" would otherwise look like "healthy".
	RollbackAssertions []Assertion `yaml:"rollbackAssertions,omitempty" json:"rollbackAssertions,omitempty"`
	// Provenance is set when this change was generated from a rendered artifact. It is
	// verified before the change runs; see VerifyProvenance.
	Provenance *Provenance `yaml:"provenance,omitempty" json:"provenance,omitempty"`
}

// Event is one thing that happened, in order.
type Event struct {
	At      time.Time `json:"at"`
	Stage   Stage     `json:"stage"`
	Device  string    `json:"device,omitempty"`
	Message string    `json:"message,omitempty"`
}

// Result is what a caller gets back, including the evidence trail.
type Result struct {
	ChangeID   string   `json:"changeId"`
	Applied    bool     `json:"applied"`
	Skipped    bool     `json:"skipped"`
	RolledBack bool     `json:"rolledBack"`
	Events     []Event  `json:"events"`
	Failures   []string `json:"failures,omitempty"`
}

// Summary renders the event trail as text for a terminal.
func (r Result) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "change %s applied=%t skipped=%t rolledBack=%t\n", r.ChangeID, r.Applied, r.Skipped, r.RolledBack)
	for _, e := range r.Events {
		fmt.Fprintf(&b, "  %-14s %-6s %s\n", e.Stage, e.Device, e.Message)
	}
	for _, f := range r.Failures {
		fmt.Fprintf(&b, "  FAILURE: %s\n", f)
	}
	return b.String()
}

// Option configures the engine.
type Option func(*Engine)

// WithCanary names the device to try first. Defaults to the first step's device.
func WithCanary(name string) Option { return func(e *Engine) { e.canary = name } }

// WithMaxRetries bounds per-device retries on apply.
func WithMaxRetries(n int) Option { return func(e *Engine) { e.maxRetries = n } }

// WithClock overrides time (tests).
func WithClock(f func() time.Time) Option { return func(e *Engine) { e.now = f } }

// WithVerifyWindow sets how long verification may keep re-checking before it
// declares failure. Real devices need this: a prefix announced on one node does
// not appear in the peer's RIB in the same instant, so a single immediate check
// would roll back a change that was working. Zero means a single check, which is
// what unit tests want.
func WithVerifyWindow(d time.Duration) Option { return func(e *Engine) { e.verifyWindow = d } }

// WithSleeper replaces the wait primitive. Temporal workflow code must not block
// on wall time: a workflow is replayed from its history, so a real sleep would be
// re-issued with different timings. workflow.Sleep is the durable equivalent and is
// injected here. The function blocks and is expected to return early when the
// workflow is cancelled.
func WithSleeper(f func(context.Context, time.Duration)) Option {
	return func(e *Engine) { e.sleep = f }
}

// Engine runs changes against a fixed set of devices.
type Engine struct {
	devices      map[string]devices.Device
	order        []string
	canary       string
	maxRetries   int
	applied      map[string]bool
	now          func() time.Time
	verifyWindow time.Duration
	sleep        func(context.Context, time.Duration)
}

// New builds an engine. Device order is the order they are given in, so staged
// rollouts are deterministic and comparable between runs.
func New(devs []devices.Device, opts ...Option) *Engine {
	e := &Engine{
		devices:    map[string]devices.Device{},
		maxRetries: 2,
		applied:    map[string]bool{},
		now:        time.Now,
	}
	for _, d := range devs {
		e.devices[d.Name()] = d
		e.order = append(e.order, d.Name())
	}
	for _, o := range opts {
		o(e)
	}
	return e
}

// ErrValidation marks a change that must never reach a device.
var ErrValidation = errors.New("change failed validation")

// ValidateChange checks a change without touching a device. Exported because both
// the CLI and the tests must be able to reject a change before anything is
// contacted, and because "nothing reached a device" is an assertion worth making
// in a test rather than a claim in a comment.
func (e *Engine) ValidateChange(ch Change) error { return e.validate(ch) }

// ErrVerification marks a change that applied but did not take effect.
var ErrVerification = errors.New("verification failed")

func (e *Engine) event(res *Result, stage Stage, device, msg string) {
	res.Events = append(res.Events, Event{At: e.now(), Stage: stage, Device: device, Message: msg})
}

func (e *Engine) fail(res *Result, stage Stage, device string, err error) error {
	res.Failures = append(res.Failures, err.Error())
	e.event(res, stage, device, err.Error())
	return err
}

// Run executes a change and returns the evidence trail either way.
func (e *Engine) Run(ctx context.Context, ch Change) (Result, error) {
	res := Result{ChangeID: ch.ID}

	if err := e.validate(ch); err != nil {
		e.event(&res, StageValidate, "", err.Error())
		res.Failures = append(res.Failures, err.Error())
		return res, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	e.event(&res, StageValidate, "", fmt.Sprintf("%d step(s), %d assertion(s)", len(ch.Steps), len(ch.Assertions)))

	// Idempotency: a replayed change (a retried webhook, a re-run after a worker
	// crash) must not touch anything a second time.
	if e.applied[ch.ID] {
		res.Skipped = true
		e.event(&res, StageDone, "", "change already applied earlier in this process; no device touched")
		return res, nil
	}

	snapshots := map[string]string{}
	for _, name := range e.touched(ch) {
		snap, err := e.devices[name].Snapshot(ctx)
		if err != nil {
			e.event(&res, StageSnapshot, name, "snapshot failed")
			if rerr := e.rollback(ctx, &res, ch, snapshots); rerr != nil {
				res.Failures = append(res.Failures, rerr.Error())
			}
			return res, e.fail(&res, StageSnapshot, name, err)
		}
		snapshots[name] = snap
		e.event(&res, StageSnapshot, name, fmt.Sprintf("%d bytes of running config captured", len(snap)))
	}

	canary := e.canary
	if canary == "" {
		canary = ch.Steps[0].Device
	}
	canaryStep, ok := e.stepFor(ch, canary)
	if !ok {
		// The canary must be a device this change actually configures.
		err := fmt.Errorf("canary device %q has no step in change %q", canary, ch.ID)
		res.Failures = append(res.Failures, err.Error())
		e.event(&res, StageValidate, canary, err.Error())
		return res, fmt.Errorf("%w: %v", ErrValidation, err)
	}

	if err := e.applyWithRetry(ctx, &res, StageCanary, canaryStep, snapshots[canaryStep.Device]); err != nil {
		if rerr := e.rollback(ctx, &res, ch, snapshots); rerr != nil {
			res.Failures = append(res.Failures, rerr.Error())
		}
		return res, e.fail(&res, StageCanary, canary, err)
	}

	// Canary verification. A failure here stops everything: this is the stage that
	// exists to prevent a bad change from reaching the rest of the fabric.
	if bad := e.settle(ctx, ch); len(bad) > 0 {
		for _, f := range bad {
			res.Failures = append(res.Failures, f)
			e.event(&res, StageCanaryVerify, "", f)
		}
		if rerr := e.rollback(ctx, &res, ch, snapshots); rerr != nil {
			res.Failures = append(res.Failures, rerr.Error())
		}
		e.event(&res, StageFailed, canary, "canary verification failed; later stages were not started")
		return res, fmt.Errorf("%w: %s", ErrVerification, strings.Join(bad, "; "))
	}
	e.event(&res, StageCanaryVerify, canary, "all assertions hold after the canary")

	for _, name := range e.order {
		if name == canary {
			continue
		}
		step, ok := e.stepFor(ch, name)
		if !ok {
			continue
		}
		if err := e.applyWithRetry(ctx, &res, StageStaged, step, snapshots[step.Device]); err != nil {
			if rerr := e.rollback(ctx, &res, ch, snapshots); rerr != nil {
				res.Failures = append(res.Failures, rerr.Error())
			}
			return res, e.fail(&res, StageStaged, name, err)
		}
		if bad := e.settle(ctx, ch); len(bad) > 0 {
			for _, f := range bad {
				res.Failures = append(res.Failures, f)
				e.event(&res, StageStaged, name, f)
			}
			if rerr := e.rollback(ctx, &res, ch, snapshots); rerr != nil {
				res.Failures = append(res.Failures, rerr.Error())
			}
			return res, fmt.Errorf("%w: %s", ErrVerification, strings.Join(bad, "; "))
		}
	}

	if bad := e.settle(ctx, ch); len(bad) > 0 {
		for _, f := range bad {
			res.Failures = append(res.Failures, f)
			e.event(&res, StageFinalVerify, "", f)
		}
		if rerr := e.rollback(ctx, &res, ch, snapshots); rerr != nil {
			res.Failures = append(res.Failures, rerr.Error())
		}
		return res, fmt.Errorf("%w: %s", ErrVerification, strings.Join(bad, "; "))
	}
	e.event(&res, StageFinalVerify, "", "all assertions hold after the full rollout")

	e.applied[ch.ID] = true
	res.Applied = true
	e.event(&res, StageDone, "", "rollout complete")
	return res, nil
}

// Verify runs the change's assertions without changing anything, for `--dry-run`
// and for pre-flight checks.
func (e *Engine) Verify(ctx context.Context, ch Change) []string {
	return e.verify(ctx, ch)
}

// settle re-checks the assertions until they hold or the window expires, and
// returns the failures from the last attempt. With a zero window it is exactly
// one check. The sleep is short because the thing being waited for is a routing
// protocol converging, not a human.
func (e *Engine) settle(ctx context.Context, ch Change) []string {
	if e.verifyWindow <= 0 {
		return e.verify(ctx, ch)
	}
	deadline := e.now().Add(e.verifyWindow)
	var bad []string
	for {
		bad = e.verify(ctx, ch)
		if len(bad) == 0 || e.now().After(deadline) {
			return bad
		}
		if err := ctx.Err(); err != nil {
			return append(bad, "verification window ended early: "+err.Error())
		}
		e.wait(ctx, 2*time.Second)
	}
}

// wait pauses between verification attempts, using the injected sleeper when there
// is one (Temporal supplies workflow.Sleep).
func (e *Engine) wait(ctx context.Context, d time.Duration) {
	if e.sleep != nil {
		e.sleep(ctx, d)
		return
	}
	time.Sleep(d)
}

func (e *Engine) validate(ch Change) error {
	if strings.TrimSpace(ch.ID) == "" {
		return fmt.Errorf("change has no id")
	}
	if len(ch.Steps) == 0 {
		return fmt.Errorf("change %q has no steps", ch.ID)
	}
	for _, s := range ch.Steps {
		if _, ok := e.devices[s.Device]; !ok {
			return fmt.Errorf("step targets unknown device %q (not in the inventory)", s.Device)
		}
		switch {
		case len(s.Commands) == 0 && s.Config == "":
			return fmt.Errorf("step for %q has neither commands nor a configuration", s.Device)
		case len(s.Commands) > 0 && s.Config != "":
			return fmt.Errorf("step for %q has both commands and a configuration; one of them is the truth and the engine will not guess which", s.Device)
		}
	}
	if len(ch.Assertions) == 0 {
		return fmt.Errorf("change %q has no assertions; a change with nothing to verify cannot be rolled out", ch.ID)
	}
	for _, a := range append(append([]Assertion{}, ch.Assertions...), ch.RollbackAssertions...) {
		if _, ok := e.devices[a.Device]; !ok {
			return fmt.Errorf("assertion targets unknown device %q", a.Device)
		}
		switch a.Kind {
		case "bgp-established":
			if a.Peer == "" {
				return fmt.Errorf("bgp-established assertion on %q needs a peer", a.Device)
			}
		case "bgp-rib-contains":
			if a.Prefix == "" {
				return fmt.Errorf("bgp-rib-contains assertion on %q needs a prefix", a.Device)
			}
		default:
			return fmt.Errorf("unknown assertion kind %q", a.Kind)
		}
	}
	return nil
}

func (e *Engine) touched(ch Change) []string {
	want := map[string]bool{}
	for _, s := range ch.Steps {
		want[s.Device] = true
	}
	out := []string{}
	for _, name := range e.order {
		if want[name] {
			out = append(out, name)
		}
	}
	return out
}

func (e *Engine) stepFor(ch Change, device string) (Step, bool) {
	for _, s := range ch.Steps {
		if s.Device == device {
			return s, true
		}
	}
	return Step{}, false
}

func (e *Engine) applyWithRetry(ctx context.Context, res *Result, stage Stage, step Step, current string) error {
	// A configuration step is reconciled against where the device is now: the configuration is
	// the intended state, so what it does not contain has to go as well as what it does.
	cmds := step.Commands
	if step.Config != "" {
		cmds = devices.ApplySession(current, step.Config)
	}
	if len(cmds) == 0 {
		return fmt.Errorf("nothing to apply on %s", step.Device)
	}
	var last error
	for attempt := 1; attempt <= e.maxRetries+1; attempt++ {
		err := e.devices[step.Device].Apply(ctx, cmds)
		if err == nil {
			e.event(res, stage, step.Device, fmt.Sprintf("applied %d command(s) (attempt %d)", len(cmds), attempt))
			return nil
		}
		last = err
		e.event(res, stage, step.Device, fmt.Sprintf("apply attempt %d failed: %v", attempt, err))
		// A device-level rejection is deterministic: the same commands will be refused again, so
		// retrying only delays the failure and multiplies the evidence. A transport failure is not,
		// and keeps its retries.
		if errors.Is(err, devices.ErrRejected) {
			e.event(res, stage, step.Device, "the device rejected a command, so this is not retried")
			return fmt.Errorf("apply rejected on %s: %w", step.Device, err)
		}
	}
	return fmt.Errorf("apply failed after %d attempt(s): %w", e.maxRetries+1, last)
}

// verify evaluates every assertion and returns the failures.
func (e *Engine) verify(ctx context.Context, ch Change) []string {
	var bad []string
	for _, a := range ch.Assertions {
		dev := e.devices[a.Device]
		switch a.Kind {
		case "bgp-established":
			sessions, err := dev.Sessions(ctx)
			if err != nil {
				bad = append(bad, fmt.Sprintf("%s: %v", a.Device, err))
				continue
			}
			found := false
			for _, s := range sessions {
				if s.Peer == a.Peer {
					found = true
					if !strings.EqualFold(s.State, "Established") {
						bad = append(bad, fmt.Sprintf("%s: session to %s is %s", a.Device, a.Peer, s.State))
					} else if s.PrefixesRcvd == 0 {
						// The trap this project has hit twice: an Established session
						// that accepted no prefixes.
						bad = append(bad, fmt.Sprintf("%s: session to %s is Established but received 0 prefixes", a.Device, a.Peer))
					}
				}
			}
			if !found {
				bad = append(bad, fmt.Sprintf("%s: no session to %s", a.Device, a.Peer))
			}
		case "bgp-rib-contains":
			has, err := ribContains(ctx, dev, a.Prefix)
			if err != nil {
				bad = append(bad, fmt.Sprintf("%s: %v", a.Device, err))
				continue
			}
			if !has {
				bad = append(bad, fmt.Sprintf("%s: received RIB does not contain %s", a.Device, a.Prefix))
			}
		}
	}
	return bad
}

func (e *Engine) rollback(ctx context.Context, res *Result, ch Change, snapshots map[string]string) error {
	e.event(res, StageRollback, "", fmt.Sprintf("restoring %d device(s)", len(snapshots)))
	var errs []string
	// Reverse order: the last thing changed is the first thing undone.
	for i := len(e.order) - 1; i >= 0; i-- {
		name := e.order[i]
		snap, ok := snapshots[name]
		if !ok {
			continue
		}
		if err := e.devices[name].Restore(ctx, snap); err != nil {
			errs = append(errs, fmt.Sprintf("restore %s: %v", name, err))
			e.event(res, StageRollback, name, "restore FAILED: "+err.Error())
			continue
		}
		e.event(res, StageRollback, name, "restored last known-good configuration")
	}

	// Restoring configuration is not the same as restoring service, so the
	// baseline assertions (when the change declares any) are checked too, with the
	// same settle window used for forward verification.
	if len(errs) == 0 && len(ch.RollbackAssertions) > 0 {
		if bad := e.settle(ctx, Change{ID: ch.ID, Assertions: ch.RollbackAssertions}); len(bad) > 0 {
			errs = append(errs, "rollback verification failed: "+strings.Join(bad, "; "))
			e.event(res, StageRollback, "", "rollback verification failed: "+strings.Join(bad, "; "))
		} else {
			e.event(res, StageRollback, "", "baseline assertions hold again: the fabric is serviceable")
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("rollback incomplete: %s", strings.Join(errs, "; "))
	}
	res.RolledBack = true
	return nil
}
