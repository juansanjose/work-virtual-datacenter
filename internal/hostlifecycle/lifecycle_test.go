package hostlifecycle

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// fakeDriver records power calls and can be told what health says, so the tests assert on the machine's
// decisions rather than on a cluster.
type fakeDriver struct {
	power      []string
	healthy    bool
	detail     string
	powerOnErr error
}

func (f *fakeDriver) PowerOn(_ context.Context, id string) error {
	if f.powerOnErr != nil {
		return f.powerOnErr
	}
	f.power = append(f.power, "on:"+id)
	return nil
}

func (f *fakeDriver) PowerOff(_ context.Context, id string) error {
	f.power = append(f.power, "off:"+id)
	return nil
}

func (f *fakeDriver) Health(_ context.Context, _ string) (bool, string) {
	return f.healthy, f.detail
}

func newMachine(t *testing.T, d Driver) *Machine {
	t.Helper()
	s := &Store{Path: filepath.Join(t.TempDir(), "hosts.json")}
	if _, err := s.Add("bm-01", "test host"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	return &Machine{Store: s, Driver: d}
}

// The happy path, with the two properties that make it meaningful: validation powers the host on, and every
// step raises the version so the history is ordered.
func TestLifecycleReachesReady(t *testing.T) {
	d := &fakeDriver{healthy: true, detail: "VMI Running"}
	m := newMachine(t, d)
	ctx := context.Background()

	steps := []struct {
		to   State
		want []string
	}{
		{Provisioning, nil},
		{Validating, []string{"on:bm-01"}},
		{Ready, nil},
	}
	version := int64(1)
	for _, s := range steps {
		h, err := m.Transition(ctx, "bm-01", s.to, "test", 0)
		if err != nil {
			t.Fatalf("to %s: %v", s.to, err)
		}
		if h.State != s.to {
			t.Errorf("state = %s, want %s", h.State, s.to)
		}
		version++
		if h.Version != version {
			t.Errorf("version = %d, want %d", h.Version, version)
		}
	}
	if len(d.power) != 1 || d.power[0] != "on:bm-01" {
		t.Errorf("driver calls = %v, want one power-on during validation", d.power)
	}
	h, _ := m.Store.Get("bm-01")
	if len(h.History) != 4 {
		t.Errorf("history = %d entries, want 4 (discovered + 3)", len(h.History))
	}
	if !h.Health.OK {
		t.Errorf("health not recorded: %+v", h.Health)
	}
}

// An illegal move names what was available. "illegal transition" alone sends the operator back to the source.
func TestIllegalTransitionNamesTheAlternatives(t *testing.T) {
	m := newMachine(t, &fakeDriver{healthy: true})
	_, err := m.Transition(context.Background(), "bm-01", Ready, "skip ahead", 0)
	var illegal ErrIllegalTransition
	if !errors.As(err, &illegal) {
		t.Fatalf("err = %v, want ErrIllegalTransition", err)
	}
	if len(illegal.Allowed) == 0 || illegal.Allowed[0] != Provisioning {
		t.Errorf("allowed = %v, want provisioning first", illegal.Allowed)
	}
}

// A stale expected version means somebody else decided in between, and the caller must re-read rather than
// overwrite.
func TestStaleVersionIsRefused(t *testing.T) {
	m := newMachine(t, &fakeDriver{healthy: true})
	ctx := context.Background()
	if _, err := m.Transition(ctx, "bm-01", Provisioning, "first", 0); err != nil {
		t.Fatalf("first: %v", err)
	}
	_, err := m.Transition(ctx, "bm-01", Validating, "second", 1)
	var stale ErrStaleVersion
	if !errors.As(err, &stale) {
		t.Fatalf("err = %v, want ErrStaleVersion", err)
	}
	if stale.Have != 2 {
		t.Errorf("have = %d, want 2", stale.Have)
	}
}

// The plan's criterion: failed health validation prevents readiness. The host does not sit in "validating"
// looking busy; it goes to quarantine with the reason, and the caller is told why.
func TestFailedHealthQuarantinesInsteadOfReady(t *testing.T) {
	d := &fakeDriver{healthy: false, detail: "VMI phase Failed: no bootable disk"}
	m := newMachine(t, d)
	ctx := context.Background()
	for _, s := range []State{Provisioning, Validating} {
		if _, err := m.Transition(ctx, "bm-01", s, "setup", 0); err != nil {
			t.Fatalf("to %s: %v", s, err)
		}
	}
	h, err := m.Transition(ctx, "bm-01", Ready, "should be ready", 0)
	var failed ErrHealthFailed
	if !errors.As(err, &failed) {
		t.Fatalf("err = %v, want ErrHealthFailed", err)
	}
	if h.State != Quarantined {
		t.Errorf("state = %s, want quarantined", h.State)
	}
	if h.Health.OK {
		t.Error("health recorded as OK although validation failed")
	}
	last := h.History[len(h.History)-1]
	if last.To != Quarantined || last.From != Validating {
		t.Errorf("last transition = %s -> %s, want validating -> quarantined", last.From, last.To)
	}
}

// Drain powers nothing down (in-flight work finishes), repair does, and validation brings it back.
func TestDrainAndRepairReturnTheHostToService(t *testing.T) {
	d := &fakeDriver{healthy: true}
	m := newMachine(t, d)
	ctx := context.Background()
	for _, s := range []State{Provisioning, Validating, Ready} {
		if _, err := m.Transition(ctx, "bm-01", s, "setup", 0); err != nil {
			t.Fatalf("to %s: %v", s, err)
		}
	}
	d.power = nil

	if _, err := m.Transition(ctx, "bm-01", Draining, "maintenance", 0); err != nil {
		t.Fatalf("draining: %v", err)
	}
	if len(d.power) != 0 {
		t.Errorf("draining touched the power state: %v", d.power)
	}
	if _, err := m.Transition(ctx, "bm-01", Repairing, "reset", 0); err != nil {
		t.Fatalf("repairing: %v", err)
	}
	if len(d.power) != 1 || d.power[0] != "off:bm-01" {
		t.Errorf("repair should power off first, got %v", d.power)
	}
	if _, err := m.Transition(ctx, "bm-01", Validating, "reboot", 0); err != nil {
		t.Fatalf("validating: %v", err)
	}
	if len(d.power) != 2 || d.power[1] != "on:bm-01" {
		t.Errorf("validation should power on, got %v", d.power)
	}
	h, err := m.Transition(ctx, "bm-01", Ready, "back in service", 0)
	if err != nil {
		t.Fatalf("ready: %v", err)
	}
	if h.State != Ready {
		t.Errorf("state = %s, want ready", h.State)
	}
}

// Decommissioned is terminal: a retired host needs a new record, because the record is what an audit reads.
func TestDecommissionedIsTerminal(t *testing.T) {
	m := newMachine(t, &fakeDriver{healthy: true})
	ctx := context.Background()
	for _, s := range []State{Provisioning, Validating, Ready, Decommissioned} {
		if _, err := m.Transition(ctx, "bm-01", s, "lifecycle", 0); err != nil {
			t.Fatalf("to %s: %v", s, err)
		}
	}
	_, err := m.Transition(ctx, "bm-01", Ready, "resurrect", 0)
	var illegal ErrIllegalTransition
	if !errors.As(err, &illegal) {
		t.Fatalf("err = %v, want ErrIllegalTransition for a terminal state", err)
	}
	if len(illegal.Allowed) != 0 {
		t.Errorf("allowed = %v, want none", illegal.Allowed)
	}
}

// State lives outside the process, so a restart does not forget that a host is draining.
func TestStateSurvivesANewStore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts.json")
	s1 := &Store{Path: path}
	if _, err := s1.Add("bm-01", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}
	m := &Machine{Store: s1, Driver: &fakeDriver{healthy: true}}
	if _, err := m.Transition(context.Background(), "bm-01", Provisioning, "start", 0); err != nil {
		t.Fatalf("Transition: %v", err)
	}

	s2 := &Store{Path: path}
	h, err := s2.Get("bm-01")
	if err != nil {
		t.Fatalf("Get from a fresh store: %v", err)
	}
	if h.State != Provisioning || h.Version != 2 {
		t.Errorf("state/version after restart = %s/%d, want provisioning/2", h.State, h.Version)
	}
	if len(h.History) != 2 {
		t.Errorf("history = %d entries, want 2", len(h.History))
	}
}

func TestDuplicateAddIsRefused(t *testing.T) {
	m := newMachine(t, &fakeDriver{healthy: true})
	if _, err := m.Store.Add("bm-01", "again"); err == nil {
		t.Error("adding an existing host was allowed, which would silently reset its history")
	}
}

// A health check is an observation, not a decision: it updates the report without bumping the version.
func TestHealthCheckDoesNotBumpTheVersion(t *testing.T) {
	d := &fakeDriver{healthy: true, detail: "ok"}
	m := newMachine(t, d)
	ctx := context.Background()
	for _, s := range []State{Provisioning, Validating, Ready} {
		if _, err := m.Transition(ctx, "bm-01", s, "setup", 0); err != nil {
			t.Fatalf("to %s: %v", s, err)
		}
	}
	before, _ := m.Store.Get("bm-01")
	d.healthy = false
	d.detail = "the guest stopped answering"
	after, err := m.CheckHealth(ctx, "bm-01")
	if err != nil {
		t.Fatalf("CheckHealth: %v", err)
	}
	if after.Version != before.Version {
		t.Errorf("version moved %d -> %d on a read-only check", before.Version, after.Version)
	}
	if after.Health.OK {
		t.Error("the unhealthy observation was not recorded")
	}
}
