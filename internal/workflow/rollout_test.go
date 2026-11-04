package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/juansanjose/virtual-datacenter/internal/devices"
)

// fake is a device that records what was done to it and can be told to fail.
type fake struct {
	name          string
	applyCalls    int
	snapshotCalls int
	restoreCalls  int
	applied       [][]string
	failApplies   int
	applyErr      error // returned by every apply, to model a device that refuses a command
	sessions      []devices.BGPSession
	rib           []string
	onApply       func(f *fake)
	onRIB         func(f *fake) []string
	ribReads      int
	failRestore   bool // restore claims success and changes nothing
}

type fakeState struct {
	Sessions []devices.BGPSession `json:"sessions"`
	RIB      []string             `json:"rib"`
	Applied  [][]string           `json:"applied"`
}

func (f *fake) Name() string { return f.name }

func (f *fake) Snapshot(_ context.Context) (string, error) {
	f.snapshotCalls++
	b, err := json.Marshal(fakeState{Sessions: f.sessions, RIB: f.rib, Applied: f.applied})
	return string(b), err
}

func (f *fake) Apply(_ context.Context, cmds []string) error {
	f.applyCalls++
	if f.applyErr != nil {
		return f.applyErr
	}
	if f.failApplies > 0 {
		f.failApplies--
		return errors.New("simulated apply failure")
	}
	f.applied = append(f.applied, cmds)
	if f.onApply != nil {
		f.onApply(f)
	}
	return nil
}

func (f *fake) Restore(_ context.Context, snap string) error {
	f.restoreCalls++
	if f.failRestore {
		return nil // the dangerous case: reports success, restores nothing
	}
	var st fakeState
	if err := json.Unmarshal([]byte(snap), &st); err != nil {
		return err
	}
	f.sessions, f.rib, f.applied = st.Sessions, st.RIB, st.Applied
	return nil
}

func (f *fake) Sessions(_ context.Context) ([]devices.BGPSession, error) { return f.sessions, nil }
func (f *fake) Addresses(_ context.Context) (map[string]string, error) {
	return map[string]string{}, nil
}

func (f *fake) RIB(_ context.Context) ([]string, error) {
	f.ribReads++
	if f.onRIB != nil {
		return f.onRIB(f), nil
	}
	return f.rib, nil
}

func healthy(name, peer string) *fake {
	return &fake{
		name:     name,
		sessions: []devices.BGPSession{{Peer: peer, State: "Established", PrefixesRcvd: 1, PrefixesSent: 1}},
		rib:      []string{"*> 10.0.0.9/32 10.1.0.9"},
	}
}

// twoDeviceChange is a change that touches both devices and asserts on the peer,
// which is where a change that never propagated shows up.
func twoDeviceChange() Change {
	return Change{
		ID: "test/advertise",
		Steps: []Step{
			{Device: "s1", Commands: []string{"network 10.10.0.0/24"}},
			{Device: "s2", Commands: []string{"network 10.11.0.0/24"}},
		},
		Assertions: []Assertion{
			{Device: "s1", Kind: "bgp-established", Peer: "10.1.0.2"},
			{Device: "s2", Kind: "bgp-rib-contains", Prefix: "10.10.0.0/24"},
		},
	}
}

func fixedClock() func() time.Time {
	t := time.Date(2026, 11, 4, 2, 0, 0, 0, time.UTC)
	return func() time.Time { return t }
}

func TestRolloutHappyPathAppliesCanaryThenRest(t *testing.T) {
	s1, s2 := healthy("s1", "10.1.0.2"), healthy("s2", "10.1.0.1")
	// the change propagates from s1 to s2's RIB
	s1.onApply = func(_ *fake) { s2.rib = append(s2.rib, "*> 10.10.0.0/24 10.1.0.1") }

	e := New([]devices.Device{s1, s2}, WithClock(fixedClock()))
	res, err := e.Run(context.Background(), twoDeviceChange())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Applied || res.Skipped || res.RolledBack {
		t.Fatalf("expected applied, not skipped, not rolled back; got %+v", res)
	}
	if s1.applyCalls != 1 || s2.applyCalls != 1 {
		t.Fatalf("expected one apply per device, got s1=%d s2=%d", s1.applyCalls, s2.applyCalls)
	}
	if s1.restoreCalls != 0 || s2.restoreCalls != 0 {
		t.Fatalf("no rollback expected on the happy path, got s1=%d s2=%d", s1.restoreCalls, s2.restoreCalls)
	}
}

// A device-level rejection is deterministic: the same commands will be refused again. The engine must
// therefore fail on the first refusal instead of retrying it, which is what a drill against the fabric
// showed it doing: three identical refusals, a slower failure, and a noisier trail.
func TestADeviceRejectionIsNotRetried(t *testing.T) {
	s1, s2 := healthy("s1", "10.1.0.2"), healthy("s2", "10.1.0.1")
	s1.applyErr = devices.ErrRejected

	e := New([]devices.Device{s1, s2}, WithClock(fixedClock()), WithMaxRetries(3))
	res, err := e.Run(context.Background(), twoDeviceChange())
	if err == nil {
		t.Fatal("a rejected apply must fail the rollout")
	}
	if s1.applyCalls != 1 {
		t.Fatalf("the rejection was retried: %d apply attempt(s)", s1.applyCalls)
	}
	if res.Applied {
		t.Fatalf("a rejected change must not be recorded as applied: %+v", res)
	}
	if s1.restoreCalls == 0 {
		t.Fatal("a failed apply must still roll the device back")
	}
	if s2.applyCalls != 0 {
		t.Fatalf("the run must stop at the canary, but s2 was applied %d time(s)", s2.applyCalls)
	}
	found := false
	for _, ev := range res.Events {
		if strings.Contains(ev.Message, "not retried") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the trail must say the refusal was not retried: %+v", res.Events)
	}
}

func TestFailedCanaryStopsRolloutAndRollsBack(t *testing.T) {
	s1, s2 := healthy("s1", "10.1.0.2"), healthy("s2", "10.1.0.1")
	// the canary breaks its own session: the assertion must fail
	s1.onApply = func(f *fake) {
		f.sessions = []devices.BGPSession{{Peer: "10.1.0.2", State: "Idle"}}
	}

	e := New([]devices.Device{s1, s2}, WithClock(fixedClock()))
	res, err := e.Run(context.Background(), twoDeviceChange())
	if !errors.Is(err, ErrVerification) {
		t.Fatalf("expected a verification error, got %v", err)
	}
	if s2.applyCalls != 0 {
		t.Fatalf("the staged rollout must not run after a failed canary; s2 got %d apply call(s)", s2.applyCalls)
	}
	if !res.RolledBack {
		t.Fatalf("expected a rollback, got %+v", res)
	}
	if s1.restoreCalls != 1 || s2.restoreCalls != 1 {
		t.Fatalf("every snapshotted device must be restored: s1=%d s2=%d", s1.restoreCalls, s2.restoreCalls)
	}
	// the staged stage must never appear in the evidence trail
	for _, ev := range res.Events {
		if ev.Stage == StageStaged {
			t.Fatalf("evidence trail contains a staged-rollout event after a failed canary: %+v", ev)
		}
	}
	found := false
	for _, ev := range res.Events {
		if ev.Stage == StageFailed {
			found = true
		}
	}
	if !found {
		t.Fatal("evidence trail should record the failure stage")
	}
}

func TestRollbackRestoresLastKnownGoodState(t *testing.T) {
	s1, s2 := healthy("s1", "10.1.0.2"), healthy("s2", "10.1.0.1")
	s1.onApply = func(f *fake) {
		f.sessions = []devices.BGPSession{{Peer: "10.1.0.2", State: "Idle"}}
	}
	e := New([]devices.Device{s1, s2}, WithClock(fixedClock()))

	// The assertion is about the session, not about a new prefix, because after a
	// rollback the post-change state is NOT expected to hold: the correct
	// expectation is that the device is back to its previous, working state. (An
	// earlier version of this test asserted that the change's own assertions held
	// after the rollback, which is the wrong invariant: those assertions describe
	// the goal that was abandoned.)
	ch := Change{
		ID:         "test/drill",
		Steps:      []Step{{Device: "s1", Commands: []string{"neighbor 10.1.0.2 remote-as 65999"}}},
		Assertions: []Assertion{{Device: "s1", Kind: "bgp-established", Peer: "10.1.0.2"}},
	}

	res, err := e.Run(context.Background(), ch)
	if !errors.Is(err, ErrVerification) {
		t.Fatalf("expected the canary verification to fail, got %v", err)
	}
	if !res.RolledBack {
		t.Fatalf("expected a rollback, got %+v", res)
	}
	// The device must be usable again, and its applied-command log must be back to
	// the snapshot (not merely "restore was called").
	if failures := e.Verify(context.Background(), ch); len(failures) != 0 {
		t.Fatalf("state was not restored, assertions still fail: %v", failures)
	}
	if len(s1.applied) != 0 {
		t.Fatalf("expected the applied-command log to be restored to the snapshot, got %v", s1.applied)
	}
	if s2.applyCalls != 0 {
		t.Fatalf("the second device must not have been touched, got %d apply call(s)", s2.applyCalls)
	}
}

func TestReplayDoesNotApplyTwice(t *testing.T) {
	s1, s2 := healthy("s1", "10.1.0.2"), healthy("s2", "10.1.0.1")
	s1.onApply = func(_ *fake) { s2.rib = append(s2.rib, "*> 10.10.0.0/24 10.1.0.1") }
	e := New([]devices.Device{s1, s2}, WithClock(fixedClock()))
	ch := twoDeviceChange()

	if _, err := e.Run(context.Background(), ch); err != nil {
		t.Fatalf("first run: %v", err)
	}
	before1, before2 := s1.applyCalls, s2.applyCalls

	res, err := e.Run(context.Background(), ch)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !res.Skipped || res.Applied {
		t.Fatalf("a replayed change must be skipped, got %+v", res)
	}
	if s1.applyCalls != before1 || s2.applyCalls != before2 {
		t.Fatalf("replay touched a device: s1 %d->%d, s2 %d->%d", before1, s1.applyCalls, before2, s2.applyCalls)
	}
	if s1.snapshotCalls != 1 {
		t.Fatalf("a skipped change should not even snapshot, got %d snapshot(s)", s1.snapshotCalls)
	}
}

func TestApplyRetriesWithinBound(t *testing.T) {
	s1, s2 := healthy("s1", "10.1.0.2"), healthy("s2", "10.1.0.1")
	s1.onApply = func(_ *fake) { s2.rib = append(s2.rib, "*> 10.10.0.0/24 10.1.0.1") }
	s1.failApplies = 2

	e := New([]devices.Device{s1, s2}, WithMaxRetries(2), WithClock(fixedClock()))
	if _, err := e.Run(context.Background(), twoDeviceChange()); err != nil {
		t.Fatalf("expected success after retries, got %v", err)
	}
	if s1.applyCalls != 3 {
		t.Fatalf("expected 3 apply attempts (1 + 2 retries), got %d", s1.applyCalls)
	}
}

func TestApplyFailureAfterRetriesRollsBack(t *testing.T) {
	s1, s2 := healthy("s1", "10.1.0.2"), healthy("s2", "10.1.0.1")
	s1.failApplies = 99

	e := New([]devices.Device{s1, s2}, WithMaxRetries(1), WithClock(fixedClock()))
	res, err := e.Run(context.Background(), twoDeviceChange())
	if err == nil {
		t.Fatal("expected failure when every apply attempt fails")
	}
	if !res.RolledBack {
		t.Fatalf("expected rollback after a failed apply, got %+v", res)
	}
	if s1.applyCalls != 2 {
		t.Fatalf("expected bounded retries (2 attempts), got %d", s1.applyCalls)
	}
	if s2.applyCalls != 0 {
		t.Fatalf("the second device must not be touched, got %d apply call(s)", s2.applyCalls)
	}
}

func TestValidationRejectsUnknownDeviceWithoutTouchingAnything(t *testing.T) {
	s1, s2 := healthy("s1", "10.1.0.2"), healthy("s2", "10.1.0.1")
	e := New([]devices.Device{s1, s2}, WithClock(fixedClock()))

	ch := twoDeviceChange()
	ch.Steps[1].Device = "s9"

	res, err := e.Run(context.Background(), ch)
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("expected a validation error, got %v", err)
	}
	if s1.snapshotCalls != 0 || s2.snapshotCalls != 0 || s1.applyCalls != 0 {
		t.Fatal("an invalid change must not reach any device")
	}
	if len(res.Events) != 1 || res.Events[0].Stage != StageValidate {
		t.Fatalf("expected exactly one validate event, got %+v", res.Events)
	}
}

func TestChangeWithoutAssertionsIsRejected(t *testing.T) {
	s1 := healthy("s1", "10.1.0.2")
	e := New([]devices.Device{s1}, WithClock(fixedClock()))
	ch := Change{ID: "x", Steps: []Step{{Device: "s1", Commands: []string{"end"}}}}
	if err := e.ValidateChange(ch); err == nil {
		t.Fatal("a change with nothing to verify must be rejected: an unverifiable rollout cannot be rolled back safely")
	}
}

func drillChange() Change {
	return Change{
		ID:         "test/drill",
		Steps:      []Step{{Device: "s1", Commands: []string{"neighbor 10.1.0.2 remote-as 65999"}}},
		Assertions: []Assertion{{Device: "s1", Kind: "bgp-established", Peer: "10.1.0.2"}},
		RollbackAssertions: []Assertion{
			{Device: "s1", Kind: "bgp-established", Peer: "10.1.0.2"},
		},
	}
}

func TestRollbackVerifiesBaselineAssertions(t *testing.T) {
	s1 := healthy("s1", "10.1.0.2")
	s1.onApply = func(f *fake) { f.sessions = []devices.BGPSession{{Peer: "10.1.0.2", State: "Idle"}} }
	e := New([]devices.Device{s1}, WithClock(fixedClock()))

	res, err := e.Run(context.Background(), drillChange())
	if !errors.Is(err, ErrVerification) {
		t.Fatalf("expected the canary verification to fail, got %v", err)
	}
	if !res.RolledBack {
		t.Fatalf("expected a successful rollback, got %+v", res)
	}
	for _, f := range res.Failures {
		if strings.Contains(f, "rollback verification failed") {
			t.Fatalf("the baseline holds after the restore, so the rollback should not report a verification failure: %v", res.Failures)
		}
	}
}

func TestRollbackVerificationCatchesARestoreThatDidNotRestore(t *testing.T) {
	s1 := healthy("s1", "10.1.0.2")
	s1.onApply = func(f *fake) { f.sessions = []devices.BGPSession{{Peer: "10.1.0.2", State: "Idle"}} }
	s1.failRestore = true // the real-world failure mode: restore() succeeds, nothing changes
	e := New([]devices.Device{s1}, WithClock(fixedClock()))

	res, err := e.Run(context.Background(), drillChange())
	if err == nil {
		t.Fatal("expected the rollout to fail")
	}
	if res.RolledBack {
		t.Fatal("a rollback that did not restore the baseline must not be reported as rolled back")
	}
	joined := strings.Join(res.Failures, " | ")
	if !strings.Contains(joined, "rollback verification failed") {
		t.Fatalf("expected a rollback verification failure, got: %s", joined)
	}
}

func TestVerificationWindowAbsorbsConvergenceDelay(t *testing.T) {
	s1, s2 := healthy("s1", "10.1.0.2"), healthy("s2", "10.1.0.1")
	// s2 only learns the prefix on its second read: the propagation delay a real
	// fabric has, and the reason a single immediate check would roll back a change
	// that is working.
	s2.onRIB = func(f *fake) []string {
		if f.ribReads < 2 {
			return f.rib
		}
		return append(f.rib, "*> 10.10.0.0/24 10.1.0.1")
	}
	e := New([]devices.Device{s1, s2}, WithVerifyWindow(15*time.Second), WithClock(fixedClock()))
	if _, err := e.Run(context.Background(), twoDeviceChange()); err != nil {
		t.Fatalf("the verification window should have absorbed the delay, got %v", err)
	}
	if s1.restoreCalls != 0 {
		t.Fatal("no rollback should have happened: the change did take effect, just not instantly")
	}
}

func TestEstablishedButZeroPrefixesIsAFailure(t *testing.T) {
	// The exact trap this project hit twice: the session is up and carries nothing.
	s1 := healthy("s1", "10.1.0.2")
	s1.sessions[0].PrefixesRcvd = 0
	e := New([]devices.Device{s1}, WithClock(fixedClock()))
	ch := Change{
		ID:         "trap",
		Steps:      []Step{{Device: "s1", Commands: []string{"end"}}},
		Assertions: []Assertion{{Device: "s1", Kind: "bgp-established", Peer: "10.1.0.2"}},
	}
	failures := e.Verify(context.Background(), ch)
	if len(failures) != 1 || !strings.Contains(failures[0], "0 prefixes") {
		t.Fatalf("expected an Established-with-zero-prefixes failure, got %v", failures)
	}
}
