// Package hostlifecycle models a simulated bare-metal host through its life: discovered, provisioned,
// validated, ready, drained, repaired, quarantined, decommissioned.
//
// It exists because the Redfish adapter can power a guest on and off, and that is not the same thing as
// knowing whether the host is fit to serve. The distinction this package encodes is the one an operations
// team lives with: a machine that is powered on is not a machine that is ready, and a machine that failed
// validation must not be handed work because nobody noticed.
//
// Three properties are deliberate:
//
//   - state is persisted outside the process (a file on the Proxmox pool), so a restart does not forget
//     that a host is draining or quarantined
//   - every transition carries a version, and the version is checked before it is applied, so two writers
//     cannot silently overwrite each other's decisions
//   - entering `ready` requires a health check to pass. A caller cannot assert readiness; it can only ask
//     for it and be told no
package hostlifecycle

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// State is a point in a host's life. The names are the plan's.
type State string

const (
	Discovered     State = "discovered"
	Provisioning   State = "provisioning"
	Validating     State = "validating"
	Ready          State = "ready"
	Draining       State = "draining"
	Repairing      State = "repairing"
	Quarantined    State = "quarantined"
	Decommissioned State = "decommissioned"
)

// transitions is the whole legal life of a host, written down in one place so that "can this host go there"
// is a lookup rather than a judgement spread across call sites.
//
// Decommissioned is terminal on purpose: a host that has been retired should require a new host record, not
// a resurrection, because the record is what an audit reads.
var transitions = map[State][]State{
	Discovered:     {Provisioning, Quarantined},
	Provisioning:   {Validating, Quarantined},
	Validating:     {Ready, Quarantined},
	Ready:          {Draining, Quarantined, Decommissioned},
	Draining:       {Repairing, Ready, Quarantined},
	Repairing:      {Validating, Ready, Quarantined},
	Quarantined:    {Repairing, Decommissioned},
	Decommissioned: {},
}

// Transition is one recorded step. Generation is the host's version after the step, so the history reads as
// a sequence rather than a set of unrelated edits.
type Transition struct {
	At         time.Time `json:"at"`
	From       State     `json:"from"`
	To         State     `json:"to"`
	Reason     string    `json:"reason"`
	Generation int64     `json:"generation"`
}

// Host is one simulated machine.
type Host struct {
	ID      string       `json:"id"`
	State   State        `json:"state"`
	Version int64        `json:"version"`
	Health  HealthReport `json:"health"`
	Power   string       `json:"power"`
	History []Transition `json:"history"`
	Created time.Time    `json:"created"`
	Updated time.Time    `json:"updated"`
	Notes   string       `json:"notes,omitempty"`
}

type HealthReport struct {
	OK     bool      `json:"ok"`
	Detail string    `json:"detail"`
	At     time.Time `json:"at"`
}

// Driver is what the machine needs from the platform: power control and a health opinion. The Redfish
// adapter's KubeVirt backend satisfies it, which is the point: the lifecycle drives the same guest a BMC
// client would.
type Driver interface {
	PowerOn(ctx context.Context, id string) error
	PowerOff(ctx context.Context, id string) error
	// Health returns whether the host is fit to serve, and a line explaining either answer.
	Health(ctx context.Context, id string) (bool, string)
}

// ErrIllegalTransition says which states were available, because "illegal transition" alone sends the caller
// back to the source to guess.
type ErrIllegalTransition struct {
	From, To State
	Allowed  []State
}

func (e ErrIllegalTransition) Error() string {
	if len(e.Allowed) == 0 {
		return fmt.Sprintf("%s is terminal: cannot move to %s", e.From, e.To)
	}
	return fmt.Sprintf("cannot move from %s to %s (allowed: %v)", e.From, e.To, e.Allowed)
}

// ErrStaleVersion is returned when the caller's expected version no longer matches, which means somebody
// else decided something in between.
type ErrStaleVersion struct{ Want, Have int64 }

func (e ErrStaleVersion) Error() string {
	return fmt.Sprintf("the host has moved on: expected version %d, it is at %d", e.Want, e.Have)
}

// ErrHealthFailed is returned when a request to become ready was refused by the health check. The host is in
// quarantine when this comes back; that is not an error in the request, it is the answer to it.
type ErrHealthFailed struct{ Detail string }

func (e ErrHealthFailed) Error() string {
	return "health validation failed, so the host was quarantined instead of made ready: " + e.Detail
}

// Store is the persistent state: one JSON file, written atomically, guarded by a mutex.
//
// A file is the right shape here. The state is small, it must survive a restart of the tool that owns it, and
// putting it in a database would make reading it during an incident require the database to be up. The write
// is temp-file plus rename so a crash mid-write cannot leave a half-parsed history.
type Store struct {
	Path string
	mu   sync.Mutex
}

type storeFile struct {
	Version int     `json:"version"`
	Hosts   []*Host `json:"hosts"`
}

func (s *Store) load() (map[string]*Host, error) {
	hosts := map[string]*Host{}
	raw, err := os.ReadFile(s.Path)
	if os.IsNotExist(err) {
		return hosts, nil
	}
	if err != nil {
		return nil, err
	}
	var f storeFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("parse %s: %w", s.Path, err)
	}
	for _, h := range f.Hosts {
		hosts[h.ID] = h
	}
	return hosts, nil
}

func (s *Store) save(hosts map[string]*Host) error {
	ids := make([]string, 0, len(hosts))
	for id := range hosts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	f := storeFile{Version: 1}
	for _, id := range ids {
		f.Hosts = append(f.Hosts, hosts[id])
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return err
	}
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path)
}

// List returns every host, sorted by id.
func (s *Store) List() ([]*Host, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	hosts, err := s.load()
	if err != nil {
		return nil, err
	}
	out := make([]*Host, 0, len(hosts))
	for _, h := range hosts {
		out = append(out, h)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID < out[b].ID })
	return out, nil
}

// Get returns one host.
func (s *Store) Get(id string) (*Host, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	hosts, err := s.load()
	if err != nil {
		return nil, err
	}
	h, ok := hosts[id]
	if !ok {
		return nil, fmt.Errorf("no such host: %s", id)
	}
	return h, nil
}

// Add registers a host in `discovered`. Adding the same id twice is refused rather than silently reset: a
// duplicate add is a caller bug or a re-imaging decision, and those want different handling.
func (s *Store) Add(id, notes string) (*Host, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	hosts, err := s.load()
	if err != nil {
		return nil, err
	}
	if _, ok := hosts[id]; ok {
		return nil, fmt.Errorf("host %s already exists; decommission it or use a new id", id)
	}
	now := time.Now().UTC()
	h := &Host{ID: id, State: Discovered, Version: 1, Notes: notes, Created: now, Updated: now,
		Power: "unknown", Health: HealthReport{OK: false, Detail: "not checked yet", At: now}}
	h.History = []Transition{{At: now, From: "", To: Discovered, Reason: "discovered", Generation: 1}}
	hosts[id] = h
	return h, s.save(hosts)
}

// Machine applies transitions.
type Machine struct {
	Store  *Store
	Driver Driver
	Now    func() time.Time
}

func (m *Machine) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now().UTC()
}

// Transition moves a host to `to`, applying the effects that state implies and refusing anything illegal.
//
// Order matters here, and it is: check the version, check the target is legal, apply the effect, run the
// health check if the target needs one, then persist. Persisting before the effect would record a decision
// that did not happen; running the effect before validating the transition would power a machine on to
// satisfy a request that was going to be refused anyway.
func (m *Machine) Transition(ctx context.Context, id string, to State, reason string, expectVersion int64) (*Host, error) {
	if m.Store == nil {
		return nil, fmt.Errorf("no store configured")
	}
	m.Store.mu.Lock()
	defer m.Store.mu.Unlock()

	hosts, err := m.Store.load()
	if err != nil {
		return nil, err
	}
	h, ok := hosts[id]
	if !ok {
		return nil, fmt.Errorf("no such host: %s", id)
	}
	if expectVersion > 0 && h.Version != expectVersion {
		return nil, ErrStaleVersion{Want: expectVersion, Have: h.Version}
	}
	if h.State == to {
		return nil, fmt.Errorf("host %s is already %s", id, to)
	}
	if !allowed(h.State, to) {
		return nil, ErrIllegalTransition{From: h.State, To: to, Allowed: transitions[h.State]}
	}

	from := h.State
	if err := m.effect(ctx, h, to); err != nil {
		return nil, err
	}

	target := to
	if to == Ready {
		ok, detail := m.checkHealth(ctx, h.ID)
		h.Health = HealthReport{OK: ok, Detail: detail, At: m.now()}
		if !ok {
			// A request to become ready that cannot be validated is not an error in the request: it is a
			// finding about the host, and the honest destination is quarantine.
			target = Quarantined
			h.State = Quarantined
			h.Version++
			h.Updated = m.now()
			h.History = append(h.History, Transition{At: m.now(), From: from, To: Quarantined,
				Reason: "health validation failed: " + detail, Generation: h.Version})
			_ = m.Store.save(hosts)
			return h, ErrHealthFailed{Detail: detail}
		}
	}

	h.State = target
	h.Version++
	h.Updated = m.now()
	h.History = append(h.History, Transition{At: m.now(), From: from, To: target, Reason: reason, Generation: h.Version})
	return h, m.Store.save(hosts)
}

func allowed(from, to State) bool {
	for _, s := range transitions[from] {
		if s == to {
			return true
		}
	}
	return false
}

// effect is what entering a state does to the machine.
func (m *Machine) effect(ctx context.Context, h *Host, to State) error {
	if m.Driver == nil {
		return nil
	}
	switch to {
	case Validating, Repairing:
		// Repair begins by taking the host out of service; validation therefore powers it back on first.
		if h.State == Draining || h.State == Quarantined {
			if err := m.Driver.PowerOff(ctx, h.ID); err != nil {
				return fmt.Errorf("power off before %s: %w", to, err)
			}
			h.Power = "Off"
		}
		if to == Validating {
			if err := m.Driver.PowerOn(ctx, h.ID); err != nil {
				return fmt.Errorf("power on for validation: %w", err)
			}
			h.Power = "On"
		}
	case Draining:
		// Draining is a decision, not an action: the host leaves service but stays up until the repair step,
		// so in-flight work can finish.
	case Decommissioned:
		if err := m.Driver.PowerOff(ctx, h.ID); err != nil {
			return fmt.Errorf("power off at decommission: %w", err)
		}
		h.Power = "Off"
	}
	return nil
}

// checkHealth asks the driver, and treats a driver failure as an unhealthy host rather than as an error: the
// question "is this fit to serve" has a safe answer when it cannot be asked.
func (m *Machine) checkHealth(ctx context.Context, id string) (bool, string) {
	if m.Driver == nil {
		return false, "no driver configured: health cannot be established"
	}
	return m.Driver.Health(ctx, id)
}

// CheckHealth refreshes a host's health without transitioning it, which is what a monitoring loop does.
func (m *Machine) CheckHealth(ctx context.Context, id string) (*Host, error) {
	m.Store.mu.Lock()
	defer m.Store.mu.Unlock()
	hosts, err := m.Store.load()
	if err != nil {
		return nil, err
	}
	h, ok := hosts[id]
	if !ok {
		return nil, fmt.Errorf("no such host: %s", id)
	}
	okHealth, detail := m.checkHealth(ctx, id)
	// The report itself does not bump the version: a health check is an observation, not a decision. The
	// version moves when something is decided *because* of it.
	h.Health = HealthReport{OK: okHealth, Detail: detail, At: m.now()}
	h.Updated = m.now()
	return h, m.Store.save(hosts)
}
