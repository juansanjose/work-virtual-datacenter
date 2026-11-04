// Package lease keeps one writer per device.
//
// The deployment identity makes replays and retries safe, but it says nothing about two *different*
// deployments aimed at the same devices: each has its own ID, so nothing would stop them from
// interleaving configuration commands on one switch. This is that missing exclusion, and it lives on
// the lab's own storage (/srv/vdc/leases) rather than in memory, because the two deployments can be
// different processes.
//
// Each decision below prevents a specific failure:
//
//   - atomic create (O_EXCL), so two acquisitions cannot both win;
//   - a TTL, so a rollout that dies without releasing does not wedge the fabric forever;
//   - a recorded takeover (StolenFrom), because "who had it, and when" is the first question;
//   - release only by the owner, so a late release cannot free somebody else's lease;
//   - all-or-nothing acquisition, so a rollout never holds half a fabric.
//
// Known narrow window: two processes taking over the SAME expired lease at the same instant can both
// proceed. Closing it properly needs compare-and-swap on the filesystem, or the lock moved into
// Temporal where the server serializes it. Recorded here rather than hidden, because the TTL makes it
// rare rather than impossible.
package lease

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// DefaultDir is where leases live: the Proxmox pool, with the rest of the lab's state.
const DefaultDir = "/srv/vdc/leases"

// Lease is one device's writer.
type Lease struct {
	Device     string    `json:"device"`
	Owner      string    `json:"owner"`
	Taken      time.Time `json:"taken"`
	Expires    time.Time `json:"expires"`
	StolenFrom string    `json:"stolenFrom,omitempty"`
}

// HeldError is a refusal that names the holder, because "busy" without a name is useless at 3am.
type HeldError struct {
	Device  string
	Owner   string
	Since   time.Time
	Expires time.Time
}

func (e *HeldError) Error() string {
	return fmt.Sprintf("%s is leased by %s since %s (until %s): nothing was changed",
		e.Device, e.Owner, e.Since.UTC().Format(time.RFC3339), e.Expires.UTC().Format(time.RFC3339))
}

func path(dir, device string) string { return filepath.Join(dir, device+".json") }

// Acquire takes the lease on one device, or refuses naming whoever holds it.
func Acquire(dir, device, owner string, ttl time.Duration, now time.Time) (Lease, error) {
	if device == "" || owner == "" {
		return Lease{}, fmt.Errorf("a lease needs both a device and an owner")
	}
	if ttl <= 0 {
		return Lease{}, fmt.Errorf("a lease needs a positive ttl")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Lease{}, err
	}
	want := Lease{Device: device, Owner: owner, Taken: now, Expires: now.Add(ttl)}

	// The uncontended case, and the only one that needs to be atomic: whoever wins O_EXCL owns it.
	f, err := os.OpenFile(path(dir, device), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err == nil {
		werr := write(f, want)
		return want, werr
	}
	if !errors.Is(err, os.ErrExist) {
		return Lease{}, err
	}

	held, err := Read(dir, device)
	if err != nil {
		return Lease{}, fmt.Errorf("cannot read the existing lease on %s: %w", device, err)
	}
	if now.Before(held.Expires) {
		return Lease{}, &HeldError{Device: device, Owner: held.Owner, Since: held.Taken, Expires: held.Expires}
	}

	// Expired: take it over, and record from whom, so the takeover is visible afterwards.
	want.StolenFrom = held.Owner
	raw, err := json.MarshalIndent(want, "", "  ")
	if err != nil {
		return Lease{}, err
	}
	tmp := path(dir, device) + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return Lease{}, err
	}
	if err := os.Rename(tmp, path(dir, device)); err != nil {
		return Lease{}, err
	}
	return want, nil
}

// AcquireAll takes every device's lease or none of them, so a rollout never holds half a fabric.
func AcquireAll(dir, owner string, ttl time.Duration, devs []string, now time.Time) ([]Lease, error) {
	var got []Lease
	for _, d := range devs {
		l, err := Acquire(dir, d, owner, ttl, now)
		if err != nil {
			// Best effort: the caller gets the original refusal, not a cleanup error.
			_ = Release(dir, owner, devicesOf(got))
			return nil, err
		}
		got = append(got, l)
	}
	return got, nil
}

// Release frees a device's lease. Only the owner may do it, and releasing what is not there is not an
// error: a retried release must be harmless.
func Release(dir, owner string, devs []string) error {
	var problems []string
	for _, d := range devs {
		held, err := Read(dir, d)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		if held.Owner != owner {
			problems = append(problems, fmt.Sprintf("%s is leased by %s, not by %s: not releasing it", d, held.Owner, owner))
			continue
		}
		if err := os.Remove(path(dir, d)); err != nil && !errors.Is(err, os.ErrNotExist) {
			problems = append(problems, err.Error())
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	return nil
}

// Read returns the lease on a device as it is on disk.
func Read(dir, device string) (Lease, error) {
	raw, err := os.ReadFile(path(dir, device))
	if err != nil {
		return Lease{}, err
	}
	var l Lease
	if err := json.Unmarshal(raw, &l); err != nil {
		return Lease{}, fmt.Errorf("lease file for %s is not readable JSON: %w", device, err)
	}
	return l, nil
}

// List returns every lease on disk, expired ones included: an operator wants to see a wedged lease,
// not have it filtered out of their view.
func List(dir string) ([]Lease, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Lease
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		l, err := Read(dir, strings.TrimSuffix(name, ".json"))
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Device < out[j].Device })
	return out, nil
}

// Expired reports whether the lease is past its expiry, i.e. takeable.
func (l Lease) Expired(now time.Time) bool { return !now.Before(l.Expires) }

func write(f *os.File, l Lease) error {
	raw, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(append(raw, '\n')); err != nil {
		f.Close()
		// A lease file that could not be written must not be left behind looking held.
		_ = os.Remove(f.Name())
		return err
	}
	return f.Close()
}

func devicesOf(ls []Lease) []string {
	out := make([]string, 0, len(ls))
	for _, l := range ls {
		out = append(out, l.Device)
	}
	return out
}
