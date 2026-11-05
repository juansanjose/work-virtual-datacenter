package redfish

import (
	"context"
	"fmt"
)

// The lifecycle machine drives a host through the same chooser that serves Redfish, rather than through a
// second path to KubeVirt. Two paths would drift: one would power a guest on while the other reported it off.
//
// These three methods are what hostlifecycle.Driver needs, so *KubeVirt satisfies it implicitly -- no adapter
// type, no wrapper, and no way for the BMC view and the lifecycle view to disagree about power state.

func (k *KubeVirt) PowerOn(ctx context.Context, id string) error {
	return k.SetPower(ctx, id, true)
}

func (k *KubeVirt) PowerOff(ctx context.Context, id string) error {
	return k.SetPower(ctx, id, false)
}

// Health answers whether the guest is fit to serve, which is stricter than whether it is powered on: a guest
// that is running but not Ready is exactly the case that must not become "ready" in the lifecycle.
func (k *KubeVirt) Health(ctx context.Context, id string) (bool, string) {
	g, err := k.Get(ctx, id)
	if err != nil {
		// A host whose state cannot be read is not healthy. Answering "healthy" because the question failed
		// would be the same false-positive this whole package exists to avoid.
		return false, fmt.Sprintf("cannot read the guest: %v", err)
	}
	if g.Power != "On" {
		return false, "the guest is not powered on"
	}
	if g.Health != "OK" {
		return false, g.Health
	}
	return true, "the guest is powered on and reports healthy"
}
