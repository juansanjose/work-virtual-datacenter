package temporalwf

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"github.com/juansanjose/virtual-datacenter/internal/drift"
	"github.com/juansanjose/virtual-datacenter/internal/events"
)

// Remediation is the reaction half of the event path: a drift observation arrives
// from JetStream, and this workflow decides whether the device can be put back and
// what happens when it cannot.
//
// Three properties are deliberate and each is tested in react_test.go:
//
//   - bounded: at most MaxAttempts repair attempts, with a cooldown between them. A
//     device that keeps failing is quarantined with a recorded reason instead of
//     being retried forever.
//   - idempotent: the workflow ID is derived from the event's own dedupe key, so a
//     redelivered event cannot start a second remediation of the same observation.
//   - honest about ordering: it re-measures the drift before repairing, because an
//     event can be delivered late, and "it is already clean" is a different outcome
//     from "I repaired it".
const (
	// DefaultMaxRemediationAttempts bounds automatic repair of one device.
	DefaultMaxRemediationAttempts = 3
	// DefaultRemediationCooldown is the wait between attempts. It exists so a device
	// that is mid-convergence is not hammered, and so a human has a window to look.
	DefaultRemediationCooldown = 30 * time.Second
)

// RemediateRequest is one drift observation to react to.
type RemediateRequest struct {
	Device      string        `json:"device"`
	Differences []string      `json:"differences"`
	DedupeKey   string        `json:"dedupeKey"`
	DetectedAt  time.Time     `json:"detectedAt"`
	MaxAttempts int           `json:"maxAttempts,omitempty"`
	Cooldown    time.Duration `json:"cooldown,omitempty"`
}

// RemediateResult is what happened. Outcome is one of: repaired, already-clean,
// quarantined.
type RemediateResult struct {
	Device      string   `json:"device"`
	Outcome     string   `json:"outcome"`
	Attempts    int      `json:"attempts"`
	Differences []string `json:"differences,omitempty"`
	Notes       []string `json:"notes,omitempty"`
}

// RemediationWorkflowIDFor derives the workflow ID from the observation, not from the
// clock: the same drift event always maps to the same execution, so a redelivered
// event is rejected as a duplicate reaction instead of repairing twice.
func RemediationWorkflowIDFor(device, dedupeKey string) string {
	sum := sha256.Sum256([]byte(dedupeKey))
	return "vdc-remediation:" + device + ":" + hex.EncodeToString(sum[:])[:12]
}

// RemediateDriftWorkflow repairs one device and gives up in a recorded way.
func RemediateDriftWorkflow(ctx workflow.Context, req RemediateRequest) (RemediateResult, error) {
	out := RemediateResult{Device: req.Device, Differences: req.Differences}

	max := req.MaxAttempts
	if max <= 0 {
		max = DefaultMaxRemediationAttempts
	}
	cooldown := req.Cooldown
	if cooldown <= 0 {
		cooldown = DefaultRemediationCooldown
	}

	ao := workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		// No automatic activity retries: the workflow's own loop is the retry
		// policy, so the attempt count stays bounded and visible.
		RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1},
	}
	ctx = workflow.WithActivityOptions(ctx, ao)

	// A quarantined device is not retried automatically. That is the whole point of
	// quarantining it.
	var marker string
	if err := workflow.ExecuteActivity(ctx, (*Activities).IsQuarantined, req.Device).Get(ctx, &marker); err != nil {
		return out, err
	}
	if marker != "" {
		out.Outcome = "quarantined"
		out.Notes = append(out.Notes, "device is quarantined, not retried automatically: "+marker)
		return out, nil
	}

	for attempt := 1; attempt <= max; attempt++ {
		out.Attempts = attempt

		// Re-measure first: the event may have been delivered after the drift was
		// already fixed, and repairing on top of a guess is how a lab gets broken.
		var diffs []string
		if err := workflow.ExecuteActivity(ctx, (*Activities).DriftDifferences, req.Device).Get(ctx, &diffs); err != nil {
			out.Notes = append(out.Notes, fmt.Sprintf("attempt %d: could not measure drift: %v", attempt, err))
			if attempt < max {
				workflow.Sleep(ctx, cooldown)
			}
			continue
		}
		if len(diffs) == 0 {
			out.Outcome = "already-clean"
			out.Notes = append(out.Notes, "the drift had already cleared when remediation started")
			return out, nil
		}

		var remaining []string
		err := workflow.ExecuteActivity(ctx, (*Activities).RestoreIntended, req.Device).Get(ctx, &remaining)
		if err == nil && len(remaining) == 0 {
			out.Outcome = "repaired"
			out.Differences = nil
			out.Notes = append(out.Notes, fmt.Sprintf("restored the intended configuration on attempt %d", attempt))
			return out, nil
		}
		if err != nil {
			out.Notes = append(out.Notes, fmt.Sprintf("attempt %d: restore failed: %v", attempt, err))
		} else {
			out.Differences = remaining
			out.Notes = append(out.Notes, fmt.Sprintf("attempt %d: restore ran but %d line(s) still differ", attempt, len(remaining)))
		}
		if attempt < max {
			workflow.Sleep(ctx, cooldown)
		}
	}

	reason := fmt.Sprintf("%d remediation attempts failed; last differences: %s",
		max, strings.Join(out.Differences, "; "))
	out.Outcome = "quarantined"
	out.Notes = append(out.Notes, "quarantined after "+strconv.Itoa(max)+" attempts")

	var markerPath string
	if err := workflow.ExecuteActivity(ctx, (*Activities).MarkQuarantined, req.Device, reason).Get(ctx, &markerPath); err != nil {
		out.Notes = append(out.Notes, "could not write the quarantine marker: "+err.Error())
	} else {
		out.Notes = append(out.Notes, "quarantine marker: "+markerPath)
	}
	var seq uint64
	if err := workflow.ExecuteActivity(ctx, (*Activities).PublishEvent,
		events.NewDeviceQuarantined(req.Device, reason, workflow.Now(ctx))).Get(ctx, &seq); err != nil {
		out.Notes = append(out.Notes, "quarantine event not published: "+err.Error())
	}
	return out, nil
}

func (a *Activities) intendedDir() string {
	if a.Intended != "" {
		return a.Intended
	}
	return drift.DefaultDir
}

func (a *Activities) quarantineDir() string {
	if a.Quarantine != "" {
		return a.Quarantine
	}
	return drift.DefaultQuarantineDir
}

// DriftDifferences measures the drift now, against the captured intended state.
func (a *Activities) DriftDifferences(ctx context.Context, name string) ([]string, error) {
	d, err := a.device(name)
	if err != nil {
		return nil, err
	}
	intended, err := drift.Load(a.intendedDir(), name)
	if err != nil {
		return nil, err
	}
	running, err := d.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	return drift.Differences(intended, running), nil
}

// RestoreIntended puts the device back to its captured intended configuration and
// reports what still differs afterwards.
//
// The remaining differences are returned as data rather than only as an error:
// "the restore ran and the device still differs" and "the restore could not run" are
// different failures, and the bounded loop needs to tell them apart.
func (a *Activities) RestoreIntended(ctx context.Context, name string) ([]string, error) {
	d, err := a.device(name)
	if err != nil {
		return nil, err
	}
	intended, err := drift.Load(a.intendedDir(), name)
	if err != nil {
		return nil, err
	}
	if err := d.Restore(ctx, intended); err != nil {
		return nil, err
	}
	running, err := d.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	return drift.Differences(intended, running), nil
}

// MarkQuarantined records the durable marker. The marker, not the workflow history,
// is what stops a later event from retrying a device that has already failed.
func (a *Activities) MarkQuarantined(ctx context.Context, name, reason string) (string, error) {
	dir := a.quarantineDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create quarantine dir %s: %w", dir, err)
	}
	marker := map[string]string{
		"device": name,
		"reason": reason,
		"at":     time.Now().UTC().Format(time.RFC3339),
	}
	b, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name+".json")
	if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
		return "", fmt.Errorf("write quarantine marker for %s: %w", name, err)
	}
	activity.GetLogger(ctx).Warn("device quarantined", "device", name, "reason", reason)
	return path, nil
}

// IsQuarantined returns the recorded reason, or "" when the device is in service.
func (a *Activities) IsQuarantined(_ context.Context, name string) (string, error) {
	b, err := os.ReadFile(filepath.Join(a.quarantineDir(), name+".json"))
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	var marker map[string]string
	if err := json.Unmarshal(b, &marker); err != nil {
		return "quarantine marker is unreadable: " + err.Error(), nil
	}
	return marker["reason"], nil
}

// ClearQuarantine is the operator's explicit return-to-service action. Automatic
// remediation stays off until someone decides the device is worth retrying.
func (a *Activities) ClearQuarantine(_ context.Context, name string) (bool, error) {
	path := filepath.Join(a.quarantineDir(), name+".json")
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
