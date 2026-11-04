// Package controller reconciles InferenceCapacity objects onto a backend.
//
// It is a plain reconcile function rather than a framework: the loop lives in cmd/vdc, and everything
// here is (ctx, namespace, name) in, error out. That keeps the decisions testable with the fake clients
// and makes the "reconcile is idempotent" property something a test can call twice and assert.
package controller

import (
	"context"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"

	"github.com/juansanjose/virtual-datacenter/api/v1alpha1"
	"github.com/juansanjose/virtual-datacenter/internal/capacity/backend"
)

// Adapters holds every backend this controller can drive. A nil field means "not available on this
// platform", and SelectBackend turns that into a refusal rather than a silent fallback.
type Adapters struct {
	VLLM      backend.Adapter
	Ray       backend.Adapter
	Simulator backend.Adapter
}

type Reconciler struct {
	Dynamic  dynamic.Interface
	Adapters Adapters
	// Now is injectable so a test can assert on time-to-ready without sleeping.
	Now func() time.Time
	// Log receives one line per transition. Optional.
	Log func(format string, args ...interface{})
}

func (r *Reconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now().UTC()
}

func (r *Reconciler) logf(format string, args ...interface{}) {
	if r.Log != nil {
		r.Log(format, args...)
	}
}

// Reconcile converges one object. It is safe to call repeatedly and concurrently, which is what the loop
// does after every restart: the operations inside are get-then-write on owned fields only.
func (r *Reconciler) Reconcile(ctx context.Context, ns, name string) error {
	res := r.Dynamic.Resource(api.GVR).Namespace(ns)

	u, err := res.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get %s/%s: %w", ns, name, err)
	}

	gen := u.GetGeneration()
	spec, err := api.SpecFrom(u)
	if err != nil {
		// A spec the API server accepted but this controller cannot read is a finding, not a retry loop.
		api.SetCondition(u, api.Condition{Type: api.CondReady, Status: "False", Reason: "InvalidSpec",
			Message: err.Error(), ObservedGeneration: gen})
		api.SetCondition(u, api.Condition{Type: api.CondProgressing, Status: "False", Reason: "InvalidSpec",
			Message: err.Error(), ObservedGeneration: gen})
		r.setPhase(u, api.PhaseDegraded)
		return r.updateStatus(ctx, res, u)
	}

	req := backend.Request{
		Namespace:     ns,
		Name:          name,
		Model:         spec.Model,
		ServedName:    spec.ServedName,
		ModelRevision: spec.ModelRevision,
		Replicas:      spec.Replicas,
		GPUPerWorker:  spec.GPU,
		Memory:        spec.Memory,
		CPU:           spec.CPU,
		NodeSelector:  spec.NodeSelector,
		MaxReadySecs:  spec.MaxReadySecs,
	}

	adapter, selErr := backend.SelectBackend(spec.Backend, r.Adapters.VLLM, r.Adapters.Ray, r.Adapters.Simulator)
	if selErr != nil {
		api.SetCondition(u, api.Condition{Type: api.CondReady, Status: "False", Reason: "BackendUnavailable",
			Message: selErr.Error(), ObservedGeneration: gen})
		r.setPhase(u, api.PhaseDegraded)
		r.history(u, gen, api.PhaseDegraded, "BackendUnavailable", selErr.Error())
		return r.updateStatus(ctx, res, u)
	}

	// ---- deletion: compensate, then release the object ---------------------------------------------
	if u.GetDeletionTimestamp() != nil {
		r.setPhase(u, api.PhaseTerminating)
		api.SetCondition(u, api.Condition{Type: api.CondReady, Status: "False", Reason: "Terminating",
			Message: "capacity is being removed", ObservedGeneration: gen})
		if err := adapter.Delete(ctx, req); err != nil {
			// The finalizer stays: an object whose resources were not removed must not be forgotten.
			api.SetCondition(u, api.Condition{Type: api.CondDeleted, Status: "False", Reason: "DeleteFailed",
				Message: err.Error(), ObservedGeneration: gen})
			_ = r.updateStatus(ctx, res, u)
			return fmt.Errorf("delete backend for %s/%s: %w", ns, name, err)
		}
		api.SetCondition(u, api.Condition{Type: api.CondDeleted, Status: "True", Reason: "Removed",
			Message: "backend resources removed", ObservedGeneration: gen})
		r.history(u, gen, api.PhaseTerminating, "Removed", "backend resources removed")
		if err := r.updateStatus(ctx, res, u); err != nil {
			return err
		}
		return r.removeFinalizer(ctx, res, u)
	}

	if err := r.ensureFinalizer(ctx, res, u); err != nil {
		return err
	}

	// ---- the ordinary path ------------------------------------------------------------------------
	state, err := adapter.Ensure(ctx, req)
	if err != nil {
		api.SetCondition(u, api.Condition{Type: api.CondReady, Status: "False", Reason: "BackendError",
			Message: err.Error(), ObservedGeneration: gen})
		r.setPhase(u, api.PhaseDegraded)
		r.history(u, gen, api.PhaseDegraded, "BackendError", err.Error())
		if uerr := r.updateStatus(ctx, res, u); uerr != nil {
			return uerr
		}
		return err
	}

	r.recordState(u, gen, spec, adapter, state)

	// The service objective has two halves, and both have to hold: how long the capacity took to arrive,
	// and the latency a measurement recorded against it. The second half is the one that makes
	// spec.serviceObjective.p95LatencyMs a promise rather than a comment -- it is read from
	// status.service.measurement, which `vdc inference bench` writes, and it is judged here rather than in
	// the tool that measured it, because a measurement that grades itself is not a check.
	//
	// Time to ready is only claimed once capacity is actually ready: a number produced before the thing it
	// measures is not a measurement.
	if state.Phase == api.PhaseReady && state.Ready >= state.Desired {
		if !u.GetCreationTimestamp().Time.IsZero() {
			secs := int(r.now().Sub(u.GetCreationTimestamp().Time).Seconds())
			if secs >= 0 {
				_ = unstructured.SetNestedField(u.Object, int64(secs), "status", "service", "timeToReadySeconds")
				timeMet := secs <= spec.MaxReadySecs
				msg := fmt.Sprintf("ready after %ds, objective is %ds", secs, spec.MaxReadySecs)

				latencyMet := true
				if p95, found, _ := unstructured.NestedInt64(u.Object, "status", "service", "measurement", "p95Ms"); found && spec.P95LatencyMs > 0 {
					latencyMet = p95 <= int64(spec.P95LatencyMs)
					msg += fmt.Sprintf("; measured p95 %dms against %dms", p95, spec.P95LatencyMs)
					_ = unstructured.SetNestedField(u.Object, latencyMet, "status", "service", "measurement", "withinObjective")
				}

				switch {
				case !latencyMet:
					api.SetCondition(u, api.Condition{Type: api.CondServiceGoal, Status: "False", Reason: "LatencyExceeded",
						Message: msg + ": the objective is not met, so a change that caused this must not be kept", ObservedGeneration: gen})
					r.history(u, gen, api.PhaseReady, "ServiceObjectiveMissed", msg)
				case !timeMet:
					api.SetCondition(u, api.Condition{Type: api.CondServiceGoal, Status: "False", Reason: "ExceededObjective",
						Message: msg, ObservedGeneration: gen})
					r.history(u, gen, api.PhaseReady, "ServiceObjectiveMissed", msg)
				default:
					api.SetCondition(u, api.Condition{Type: api.CondServiceGoal, Status: "True", Reason: "WithinObjective",
						Message: msg, ObservedGeneration: gen})
				}
			}
		}
	}

	return r.updateStatus(ctx, res, u)
}

// recordState turns a backend State into the status a consumer reads. The mapping lives here, in one
// place, so a new backend cannot invent its own vocabulary for "not enough capacity".
func (r *Reconciler) recordState(u *unstructured.Unstructured, gen int64, spec api.Spec,
	adapter backend.Adapter, state backend.State) {

	_ = unstructured.SetNestedField(u.Object, adapter.Name(), "status", "backend")
	_ = unstructured.SetNestedField(u.Object, state.Simulated, "status", "simulated")
	_ = unstructured.SetNestedField(u.Object, int64(state.Desired), "status", "capacity", "desired")
	_ = unstructured.SetNestedField(u.Object, int64(state.Ready), "status", "capacity", "ready")
	_ = unstructured.SetNestedField(u.Object, spec.ServedName, "status", "service", "modelName")
	if state.Endpoint != "" {
		_ = unstructured.SetNestedField(u.Object, state.Endpoint, "status", "service", "endpoint")
	}

	switch state.Phase {
	case api.PhaseReady:
		api.SetCondition(u, api.Condition{Type: api.CondCapacity, Status: "True", Reason: "Admitted",
			Message: fmt.Sprintf("%d of %d worker(s) ready", state.Ready, state.Desired), ObservedGeneration: gen})
		api.SetCondition(u, api.Condition{Type: api.CondProgressing, Status: "False", Reason: "Complete",
			Message: "capacity is ready", ObservedGeneration: gen})
		api.SetCondition(u, api.Condition{Type: api.CondModelServing, Status: "True", Reason: "Serving",
			Message: "the readiness probe passes, so the engine is serving", ObservedGeneration: gen})
		api.SetCondition(u, api.Condition{Type: api.CondReady, Status: "True", Reason: "Ready",
			Message: state.Message, ObservedGeneration: gen})
		r.setPhase(u, api.PhaseReady)
		r.history(u, gen, api.PhaseReady, "Ready", state.Message)

	case api.PhaseInsufficientCapacity:
		// Not an error and not a retry: it is an answer, and it must be visible as one.
		api.SetCondition(u, api.Condition{Type: api.CondCapacity, Status: "False", Reason: "InsufficientCapacity",
			Message: state.Message, ObservedGeneration: gen})
		api.SetCondition(u, api.Condition{Type: api.CondReady, Status: "False", Reason: "InsufficientCapacity",
			Message: state.Message, ObservedGeneration: gen})
		api.SetCondition(u, api.Condition{Type: api.CondProgressing, Status: "False", Reason: "Blocked",
			Message: "waiting for capacity", ObservedGeneration: gen})
		r.setPhase(u, api.PhaseInsufficientCapacity)
		r.history(u, gen, api.PhaseInsufficientCapacity, "InsufficientCapacity", state.Message)

	case api.PhaseDegraded:
		api.SetCondition(u, api.Condition{Type: api.CondReady, Status: "False", Reason: "Degraded",
			Message: state.Message, ObservedGeneration: gen})
		r.setPhase(u, api.PhaseDegraded)
		r.history(u, gen, api.PhaseDegraded, "Degraded", state.Message)

	case api.PhaseProvisioning:
		api.SetCondition(u, api.Condition{Type: api.CondProgressing, Status: "True", Reason: "Provisioning",
			Message: state.Message, ObservedGeneration: gen})
		api.SetCondition(u, api.Condition{Type: api.CondReady, Status: "False", Reason: "Provisioning",
			Message: state.Message, ObservedGeneration: gen})
		r.setPhase(u, api.PhaseProvisioning)
		r.history(u, gen, api.PhaseProvisioning, "Provisioning", state.Message)

	default:
		api.SetCondition(u, api.Condition{Type: api.CondReady, Status: "False", Reason: "Pending",
			Message: state.Message, ObservedGeneration: gen})
		r.setPhase(u, api.PhasePending)
		r.history(u, gen, api.PhasePending, "Pending", state.Message)
	}
}

func (r *Reconciler) setPhase(u *unstructured.Unstructured, phase string) {
	_ = unstructured.SetNestedField(u.Object, phase, "status", "capacity", "phase")
}

func (r *Reconciler) history(u *unstructured.Unstructured, gen int64, phase, reason, message string) {
	api.AppendHistory(u, gen, phase, reason, message)
	r.logf("%s/%s gen=%d %s (%s): %s", u.GetNamespace(), u.GetName(), gen, phase, reason, message)
}

func (r *Reconciler) updateStatus(ctx context.Context, res dynamic.ResourceInterface, u *unstructured.Unstructured) error {
	if err := unstructured.SetNestedField(u.Object, u.GetGeneration(), "status", "observedGeneration"); err != nil {
		return err
	}
	_, err := res.UpdateStatus(ctx, u, metav1.UpdateOptions{})
	if apierrors.IsConflict(err) {
		// Another writer got there first; the next reconcile reads the fresh object. Not an error worth
		// shouting about, and not a reason to lose the reconcile.
		return nil
	}
	return err
}

func (r *Reconciler) ensureFinalizer(ctx context.Context, res dynamic.ResourceInterface, u *unstructured.Unstructured) error {
	for _, f := range u.GetFinalizers() {
		if f == api.Finalizer {
			return nil
		}
	}
	u.SetFinalizers(append(u.GetFinalizers(), api.Finalizer))
	_, err := res.Update(ctx, u, metav1.UpdateOptions{})
	return err
}

func (r *Reconciler) removeFinalizer(ctx context.Context, res dynamic.ResourceInterface, u *unstructured.Unstructured) error {
	kept := make([]string, 0, len(u.GetFinalizers()))
	for _, f := range u.GetFinalizers() {
		if f != api.Finalizer {
			kept = append(kept, f)
		}
	}
	u.SetFinalizers(kept)
	_, err := res.Update(ctx, u, metav1.UpdateOptions{})
	return err
}

// ReconcileAll walks every object in the namespace once. The loop calls this on start and on resync, so a
// controller restart picks up objects it never saw rather than waiting for an event that may not come.
func (r *Reconciler) ReconcileAll(ctx context.Context, ns string) (int, error) {
	list, err := r.Dynamic.Resource(api.GVR).Namespace(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return 0, err
	}
	n := 0
	var firstErr error
	for i := range list.Items {
		if err := r.Reconcile(ctx, ns, list.Items[i].GetName()); err != nil && firstErr == nil {
			firstErr = err
		}
		n++
	}
	return n, firstErr
}
