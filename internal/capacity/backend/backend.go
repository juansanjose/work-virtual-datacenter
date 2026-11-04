// Package backend is the seam between the declarative contract and whatever actually serves the model.
//
// The contract exists so that choosing a backend is the platform's decision, not the consumer's. That
// only holds if the consumers of this package see one interface and no backend-specific types, so the
// interface deals in a Request and a State and nothing else. A backend that needs to know it is a
// Deployment (vLLM) keeps that knowledge inside its own file.
package backend

import (
	"context"
	"fmt"
)

// Request is everything a backend may need to satisfy one capacity request. It is deliberately plain:
// no Kubernetes types, so a simulator, a real adapter and a test double all look the same.
type Request struct {
	Namespace     string
	Name          string
	Model         string
	ServedName    string
	ModelRevision string
	Replicas      int
	GPUPerWorker  int
	Memory        string
	CPU           string
	NodeSelector  map[string]string
	MaxReadySecs  int
}

// State is what a backend reports back. Phase is a constraint the controller turns into conditions, not
// a sentence the backend gets to write into the object.
type State struct {
	Phase     string // Pending, Provisioning, Ready, Degraded, InsufficientCapacity
	Ready     int
	Desired   int
	Endpoint  string
	Message   string
	Simulated bool
}

// Adapter is the whole contract. Ensure must be idempotent: calling it twice with the same request must
// leave one set of resources, not two, because a controller restarts and re-lists.
type Adapter interface {
	// Name is what gets written to status.backend, so a consumer can see which path was taken.
	Name() string
	// Ensure converges the backend towards the request and reports what it observed.
	Ensure(ctx context.Context, req Request) (State, error)
	// Delete removes everything Ensure created. It must succeed when the resources are already gone.
	Delete(ctx context.Context, req Request) error
}

// SelectBackend applies the preference in spec.backend. `auto` means "use a path validated on this
// platform"; the simulator is never chosen by auto, because a request that silently got a simulation
// would look satisfied while nothing was serving.
func SelectBackend(preference string, vllm, ray, sim Adapter) (Adapter, error) {
	switch preference {
	case "", "auto":
		if vllm != nil {
			return vllm, nil
		}
		if ray != nil {
			return ray, nil
		}
		return nil, fmt.Errorf("no backend is available for this platform")
	case "vllm":
		if vllm == nil {
			return nil, fmt.Errorf("spec.backend is vllm but this controller has no vllm adapter")
		}
		return vllm, nil
	case "ray":
		if ray == nil {
			return nil, fmt.Errorf("spec.backend is ray but this controller has no ray adapter yet")
		}
		return ray, nil
	case "simulator":
		if sim == nil {
			return nil, fmt.Errorf("spec.backend is simulator but this controller has no simulator adapter")
		}
		return sim, nil
	}
	return nil, fmt.Errorf("unknown backend %q", preference)
}
