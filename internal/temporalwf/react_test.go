package temporalwf

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"
)

func remediateEnv(t *testing.T) (*testsuite.TestWorkflowEnvironment, *Activities) {
	t.Helper()
	suite := &testsuite.WorkflowTestSuite{}
	env := suite.NewTestWorkflowEnvironment()
	acts := &Activities{}
	env.RegisterActivity(acts)
	return env, acts
}

func TestRemediationRepairsAndStopsAtTheFirstSuccess(t *testing.T) {
	env, acts := remediateEnv(t)
	env.OnActivity(acts.IsQuarantined, mock.Anything, "s1").Return("", nil).Once()
	env.OnActivity(acts.DriftDifferences, mock.Anything, "s1").Return([]string{"missing: x"}, nil).Once()
	env.OnActivity(acts.RestoreIntended, mock.Anything, "s1").Return([]string{}, nil).Once()

	env.ExecuteWorkflow(RemediateDriftWorkflow, RemediateRequest{Device: "s1", MaxAttempts: 3, Cooldown: time.Second})
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())

	var out RemediateResult
	require.NoError(t, env.GetWorkflowResult(&out))
	require.Equal(t, "repaired", out.Outcome)
	require.Equal(t, 1, out.Attempts, "a successful repair must not be retried")
	require.Empty(t, out.Differences)
	env.AssertExpectations(t)
}

// An event can be delivered after the drift has already been fixed. Repairing on top
// of a guess is how a lab gets broken, so the workflow re-measures first.
func TestRemediationNoticesTheDriftAlreadyCleared(t *testing.T) {
	env, acts := remediateEnv(t)
	env.OnActivity(acts.IsQuarantined, mock.Anything, "s1").Return("", nil).Once()
	env.OnActivity(acts.DriftDifferences, mock.Anything, "s1").Return([]string{}, nil).Once()

	env.ExecuteWorkflow(RemediateDriftWorkflow, RemediateRequest{Device: "s1", MaxAttempts: 3, Cooldown: time.Second})
	require.NoError(t, env.GetWorkflowError())

	var out RemediateResult
	require.NoError(t, env.GetWorkflowResult(&out))
	require.Equal(t, "already-clean", out.Outcome)
	require.Equal(t, 1, out.Attempts)
	require.Zero(t, out.Attempts-1)
	env.AssertNotCalled(t, "RestoreIntended", mock.Anything, "s1")
}

// Bounded: exactly MaxAttempts repairs, then quarantine with the reason recorded and
// published. No endless retry loop.
func TestRemediationIsBoundedAndQuarantines(t *testing.T) {
	env, acts := remediateEnv(t)
	env.OnActivity(acts.IsQuarantined, mock.Anything, "s1").Return("", nil).Once()
	env.OnActivity(acts.DriftDifferences, mock.Anything, "s1").Return([]string{"missing: x"}, nil)
	env.OnActivity(acts.RestoreIntended, mock.Anything, "s1").Return([]string{"missing: x"}, nil).Times(2)
	env.OnActivity(acts.MarkQuarantined, mock.Anything, "s1", mock.Anything).Return("/srv/vdc/quarantine/s1.json", nil).Once()
	env.OnActivity(acts.PublishEvent, mock.Anything, mock.Anything).Return(uint64(7), nil).Once()

	env.ExecuteWorkflow(RemediateDriftWorkflow, RemediateRequest{Device: "s1", MaxAttempts: 2, Cooldown: time.Second})
	require.NoError(t, env.GetWorkflowError())

	var out RemediateResult
	require.NoError(t, env.GetWorkflowResult(&out))
	require.Equal(t, "quarantined", out.Outcome)
	require.Equal(t, 2, out.Attempts, "the attempt count must stop at the configured bound")
	require.Contains(t, strings.Join(out.Notes, "\n"), "quarantine marker",
		"the quarantine must be recorded durably, not only in the workflow result")
	env.AssertExpectations(t)
}

// A quarantined device is not retried automatically: that is what quarantining means.
func TestQuarantinedDeviceIsNotRetried(t *testing.T) {
	env, acts := remediateEnv(t)
	env.OnActivity(acts.IsQuarantined, mock.Anything, "s1").Return("2 remediation attempts failed", nil).Once()

	env.ExecuteWorkflow(RemediateDriftWorkflow, RemediateRequest{Device: "s1", MaxAttempts: 2, Cooldown: time.Second})
	require.NoError(t, env.GetWorkflowError())

	var out RemediateResult
	require.NoError(t, env.GetWorkflowResult(&out))
	require.Equal(t, "quarantined", out.Outcome)
	require.Zero(t, out.Attempts)
	env.AssertNotCalled(t, "DriftDifferences", mock.Anything, "s1")
	env.AssertNotCalled(t, "RestoreIntended", mock.Anything, "s1")
}

// The workflow ID is the idempotency key: same observation -> same execution, so a
// redelivered event cannot start a second remediation. A different observation is a
// different execution.
func TestRemediationWorkflowIDIsDerivedFromTheObservation(t *testing.T) {
	a := RemediationWorkflowIDFor("s1", "drift:s1:abc123")
	b := RemediationWorkflowIDFor("s1", "drift:s1:abc123")
	c := RemediationWorkflowIDFor("s1", "drift:s1:def456")
	d := RemediationWorkflowIDFor("s2", "drift:s1:abc123")

	require.Equal(t, a, b, "the same observation must map to the same execution")
	require.NotEqual(t, a, c, "different drift must not be rejected as a duplicate reaction")
	require.NotEqual(t, a, d, "another device must not share an execution")
	require.Contains(t, a, "vdc-remediation:s1:")
}
