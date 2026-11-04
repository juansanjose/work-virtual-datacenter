// Package devices turns "a network device" into the interface the rollout engine
// drives: snapshot, apply, verify, restore.
//
// The engine never touches a CLI. That is deliberate: the same rollout logic runs
// against a fake in unit tests and against the real SONiC fabric in the lab, so a
// bug in the workflow shows up in a test rather than in a canary on hardware.
package devices

import "context"

// BGPSession is one neighbor's view, as reported by the device itself.
type BGPSession struct {
	Peer         string
	State        string
	PrefixesRcvd int
	PrefixesSent int
}

// Device is the minimum a rollout needs from a network element.
type Device interface {
	// Name is the inventory name, used in events and assertions.
	Name() string

	// Snapshot returns an opaque, restorable representation of the device's
	// current configuration. It must be usable by Restore without any other
	// context, because a rollback may happen in a different process run.
	Snapshot(ctx context.Context) (string, error)

	// Apply pushes an ordered list of configuration commands. Callers treat it
	// as idempotent: applying the same commands twice must not compound.
	Apply(ctx context.Context, commands []string) error

	// Restore returns the device to a snapshot from Snapshot.
	Restore(ctx context.Context, snapshot string) error

	// Sessions reports the BGP sessions this device believes it has.
	Sessions(ctx context.Context) ([]BGPSession, error)

	// Addresses reports the device's interface addresses, keyed by interface name.
	Addresses(ctx context.Context) (map[string]string, error)
}
