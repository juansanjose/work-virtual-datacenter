package backend

import "context"

// Simulator stands in for capacity that does not exist, and says so in every field it returns.
//
// It exists because the plan's later phases want to reason about placement across many GPUs that this
// host does not have, and because a controller's reconcile logic should be exercisable without a GPU.
// The one rule it enforces is that a simulated result can never be mistaken for a measured one:
// State.Simulated is always true, and the controller writes that into status.simulated, which is what
// the docs and the evidence then read.
//
// It deliberately does not scale with replicas: a simulator that reports N healthy workers would be
// simulating the thing under test rather than the platform.
type Simulator struct {
	// GPUPerNode is what the simulation assumes it has. It is a field so a test can pin the assumption
	// instead of inheriting a constant.
	GPUPerNode int
}

func (s *Simulator) Name() string { return "simulator" }

func (s *Simulator) Ensure(_ context.Context, req Request) (State, error) {
	gpu := s.GPUPerNode
	if gpu == 0 {
		gpu = 1
	}
	if need := req.Replicas * req.GPUPerWorker; need > gpu {
		return State{
			Phase:     PhaseInsufficientCapacity,
			Desired:   req.Replicas,
			Message:   "simulated node capacity exceeded: this backend assumes one GPU",
			Simulated: true,
		}, nil
	}
	return State{
		Phase:     PhaseReady,
		Ready:     req.Replicas,
		Desired:   req.Replicas,
		Endpoint:  "simulator://" + req.Namespace + "/" + req.Name,
		Message:   "simulated: nothing is served and no GPU is held",
		Simulated: true,
	}, nil
}

func (s *Simulator) Delete(_ context.Context, _ Request) error { return nil }

// Phase names are duplicated here rather than imported from the api package: backend must not depend on
// the API package, otherwise the seam that lets a backend be swapped stops being a seam. The controller
// is where the two vocabularies meet, and that is where the mapping is tested.
const (
	PhaseReady                = "Ready"
	PhaseInsufficientCapacity = "InsufficientCapacity"
)
