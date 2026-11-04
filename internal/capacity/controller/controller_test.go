package controller

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"

	"github.com/juansanjose/virtual-datacenter/api/v1alpha1"
	"github.com/juansanjose/virtual-datacenter/internal/capacity/backend"
)

const ns = "inference"

// capacityObject builds the object the API server would have stored, so the tests exercise the parsing as
// well as the reconcile.
func capacityObject(name string, generation int64, replicas, gpu int, bk string) *unstructured.Unstructured {
	spec := map[string]interface{}{
		"model":      "Qwen/Qwen2.5-0.5B-Instruct",
		"servedName": name,
		"backend":    bk,
		"capacity":   map[string]interface{}{"replicas": int64(replicas)},
		"resources":  map[string]interface{}{"gpu": int64(gpu), "memory": "12Gi"},
		"topology":   map[string]interface{}{"nodeSelector": map[string]interface{}{"nvidia.com/gpu.product": "Tesla-T4"}},
		"serviceObjective": map[string]interface{}{
			"maxTimeToReadySeconds": int64(300), "p95LatencyMs": int64(2000),
		},
	}
	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": api.Group + "/" + api.Version,
		"kind":       api.Kind,
		"metadata": map[string]interface{}{
			"name":              name,
			"namespace":         ns,
			"generation":        generation,
			"uid":               "uid-" + name,
			"creationTimestamp": time.Now().Add(-30 * time.Second).UTC().Format(time.RFC3339),
		},
		"spec": spec,
	}}
}

func newDynamic(objs ...runtime.Object) *dynamicfake.FakeDynamicClient {
	return dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{api.GVR: api.Kind + "List"},
		objs...)
}

func fakeGPUs(n int) func(context.Context, map[string]string, int, map[string]string) (int, error) {
	return func(context.Context, map[string]string, int, map[string]string) (int, error) { return n, nil }
}

func newReconciler(kube *fake.Clientset, dyn *dynamicfake.FakeDynamicClient, gpus int) *Reconciler {
	return &Reconciler{
		Dynamic: dyn,
		Adapters: Adapters{
			VLLM:      &backend.VLLM{Kube: kube, GPUAvailable: fakeGPUs(gpus)},
			Simulator: &backend.Simulator{GPUPerNode: 1},
		},
		Now: func() time.Time { return time.Now().UTC() },
	}
}

// The first reconcile has to do three things that are individually testable and jointly the contract:
// create the backend, protect the object with a finalizer, and record the generation it acted on.
func TestReconcileCreatesBackendAndReportsGeneration(t *testing.T) {
	obj := capacityObject("qwen-small", 3, 1, 1, api.BackendVLLM)
	dyn := newDynamic(obj)
	kube := fake.NewSimpleClientset()
	r := newReconciler(kube, dyn, 4)

	if err := r.Reconcile(context.Background(), ns, "qwen-small"); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}

	u, err := dyn.Resource(api.GVR).Namespace(ns).Get(context.Background(), "qwen-small", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got := u.GetFinalizers(); len(got) == 0 || got[0] != api.Finalizer {
		t.Errorf("finalizers = %v, want %s", got, api.Finalizer)
	}
	observed, _, _ := unstructured.NestedInt64(u.Object, "status", "observedGeneration")
	if observed != 3 {
		t.Errorf("observedGeneration = %d, want 3: a consumer must be able to tell seen from pending", observed)
	}
	phase, _, _ := unstructured.NestedString(u.Object, "status", "capacity", "phase")
	if phase != api.PhaseProvisioning && phase != api.PhasePending {
		t.Errorf("phase = %q, want Provisioning or Pending while nothing is ready", phase)
	}
	if _, err := kube.AppsV1().Deployments(ns).Get(context.Background(), "qwen-small", metav1.GetOptions{}); err != nil {
		t.Errorf("deployment: %v", err)
	}

	conds, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
	if len(conds) == 0 {
		t.Fatal("no conditions were written")
	}
	for _, c := range conds {
		m := c.(map[string]interface{})
		if gen, ok := m["observedGeneration"].(int64); !ok || gen != 3 {
			t.Errorf("condition %v carries observedGeneration %v, want 3", m["type"], m["observedGeneration"])
		}
	}
}

// Reconciling twice must leave one deployment. This is the property that makes a controller restart safe,
// and the fake counts objects, so a duplicate would be visible.
func TestReconcileIsIdempotent(t *testing.T) {
	dyn := newDynamic(capacityObject("qwen-small", 1, 1, 1, api.BackendVLLM))
	kube := fake.NewSimpleClientset()
	r := newReconciler(kube, dyn, 4)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if err := r.Reconcile(ctx, ns, "qwen-small"); err != nil {
			t.Fatalf("Reconcile %d: %v", i, err)
		}
	}
	list, err := kube.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("deployments = %d after three reconciles, want 1", len(list.Items))
	}
	u, _ := dyn.Resource(api.GVR).Namespace(ns).Get(ctx, "qwen-small", metav1.GetOptions{})
	hist, _, _ := unstructured.NestedSlice(u.Object, "status", "history")
	if len(hist) > 4 {
		t.Errorf("history grew to %d entries in three identical reconciles: %v", len(hist), hist)
	}
}

// No GPU is an answer, not an error and not a pending deployment.
func TestReconcileReportsInsufficientCapacity(t *testing.T) {
	dyn := newDynamic(capacityObject("qwen-small", 2, 1, 1, api.BackendVLLM))
	kube := fake.NewSimpleClientset()
	r := newReconciler(kube, dyn, 0)

	if err := r.Reconcile(context.Background(), ns, "qwen-small"); err != nil {
		t.Fatalf("Reconcile returned an error for insufficient capacity: %v", err)
	}
	u, _ := dyn.Resource(api.GVR).Namespace(ns).Get(context.Background(), "qwen-small", metav1.GetOptions{})
	phase, _, _ := unstructured.NestedString(u.Object, "status", "capacity", "phase")
	if phase != api.PhaseInsufficientCapacity {
		t.Errorf("phase = %q, want %s", phase, api.PhaseInsufficientCapacity)
	}
	conds, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
	found := false
	for _, c := range conds {
		m := c.(map[string]interface{})
		if m["type"] == api.CondCapacity && m["reason"] == "InsufficientCapacity" {
			found = true
			if m["status"] != "False" {
				t.Errorf("condition status = %v, want False", m["status"])
			}
		}
	}
	if !found {
		t.Error("no CapacityAdmitted condition with reason InsufficientCapacity")
	}
	if _, err := kube.AppsV1().Deployments(ns).Get(context.Background(), "qwen-small", metav1.GetOptions{}); err == nil {
		t.Error("a deployment was created despite the refusal")
	}
}

// A request for the simulator is served by the simulator, and the object says so.
func TestReconcileSimulatorIsLabelled(t *testing.T) {
	dyn := newDynamic(capacityObject("sim", 1, 1, 1, api.BackendSimulator))
	kube := fake.NewSimpleClientset()
	r := newReconciler(kube, dyn, 1)

	if err := r.Reconcile(context.Background(), ns, "sim"); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	u, _ := dyn.Resource(api.GVR).Namespace(ns).Get(context.Background(), "sim", metav1.GetOptions{})
	sim, _, _ := unstructured.NestedBool(u.Object, "status", "simulated")
	bk, _, _ := unstructured.NestedString(u.Object, "status", "backend")
	if !sim || bk != "simulator" {
		t.Errorf("status.simulated = %v, backend = %q; a simulation must be labelled", sim, bk)
	}
	if _, err := kube.AppsV1().Deployments(ns).Get(context.Background(), "sim", metav1.GetOptions{}); err == nil {
		t.Error("the simulator created a deployment; it must simulate, not provision")
	}
}

// A request for a backend this controller does not have must be refused, not quietly satisfied elsewhere.
func TestReconcileRefusesAnUnavailableBackend(t *testing.T) {
	dyn := newDynamic(capacityObject("ray-job", 1, 1, 1, api.BackendRay))
	kube := fake.NewSimpleClientset()
	r := newReconciler(kube, dyn, 4)

	if err := r.Reconcile(context.Background(), ns, "ray-job"); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	u, _ := dyn.Resource(api.GVR).Namespace(ns).Get(context.Background(), "ray-job", metav1.GetOptions{})
	phase, _, _ := unstructured.NestedString(u.Object, "status", "capacity", "phase")
	if phase != api.PhaseDegraded {
		t.Errorf("phase = %q, want Degraded", phase)
	}
	conds, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
	for _, c := range conds {
		m := c.(map[string]interface{})
		if m["reason"] == "BackendUnavailable" {
			return
		}
	}
	t.Error("no condition with reason BackendUnavailable")
}

// Ready capacity reports an endpoint and how long it took, and the objective is judged against the spec.
func TestReconcileReportsReadyAndTimeToReady(t *testing.T) {
	dyn := newDynamic(capacityObject("qwen-small", 1, 1, 1, api.BackendVLLM))
	kube := fake.NewSimpleClientset(&appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "qwen-small", Namespace: ns},
		Spec:       appsv1.DeploymentSpec{Replicas: ptr.To(int32(1))},
		Status:     appsv1.DeploymentStatus{ReadyReplicas: 1, Replicas: 1},
	})
	r := newReconciler(kube, dyn, 4)

	if err := r.Reconcile(context.Background(), ns, "qwen-small"); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	u, _ := dyn.Resource(api.GVR).Namespace(ns).Get(context.Background(), "qwen-small", metav1.GetOptions{})
	phase, _, _ := unstructured.NestedString(u.Object, "status", "capacity", "phase")
	if phase != api.PhaseReady {
		t.Fatalf("phase = %q, want Ready", phase)
	}
	ready, _, _ := unstructured.NestedInt64(u.Object, "status", "capacity", "ready")
	if ready != 1 {
		t.Errorf("ready = %d, want 1", ready)
	}
	ttr, _, _ := unstructured.NestedInt64(u.Object, "status", "service", "timeToReadySeconds")
	if ttr <= 0 {
		t.Errorf("timeToReadySeconds = %d, want the elapsed time", ttr)
	}
	ep, _, _ := unstructured.NestedString(u.Object, "status", "service", "endpoint")
	if ep == "" {
		t.Error("no endpoint on a ready capacity")
	}
}

// Deletion compensates: the backend goes first, then the finalizer is released. An object whose resources
// were not removed must keep its finalizer, so the test asserts both orders.
func TestReconcileDeletionRemovesBackendThenReleasesFinalizer(t *testing.T) {
	obj := capacityObject("qwen-small", 1, 1, 1, api.BackendVLLM)
	obj.SetFinalizers([]string{api.Finalizer})
	now := metav1.Now()
	obj.SetDeletionTimestamp(&now)
	dyn := newDynamic(obj)
	kube := fake.NewSimpleClientset(
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "qwen-small", Namespace: ns}},
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "qwen-small", Namespace: ns}},
	)
	r := newReconciler(kube, dyn, 4)

	if err := r.Reconcile(context.Background(), ns, "qwen-small"); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if _, err := kube.AppsV1().Deployments(ns).Get(context.Background(), "qwen-small", metav1.GetOptions{}); err == nil {
		t.Error("the deployment survived deletion")
	}
	if _, err := kube.CoreV1().Services(ns).Get(context.Background(), "qwen-small", metav1.GetOptions{}); err == nil {
		t.Error("the service survived deletion")
	}
	u, err := dyn.Resource(api.GVR).Namespace(ns).Get(context.Background(), "qwen-small", metav1.GetOptions{})
	if err == nil {
		for _, f := range u.GetFinalizers() {
			if f == api.Finalizer {
				t.Error("the finalizer was not released, so the object can never be removed")
			}
		}
	}
}

// A spec this controller cannot read is reported, not retried forever.
func TestReconcileReportsAnUnreadableSpec(t *testing.T) {
	obj := capacityObject("broken", 1, 1, 1, api.BackendVLLM)
	unstructured.RemoveNestedField(obj.Object, "spec", "model")
	dyn := newDynamic(obj)
	r := newReconciler(fake.NewSimpleClientset(), dyn, 4)

	if err := r.Reconcile(context.Background(), ns, "broken"); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	u, _ := dyn.Resource(api.GVR).Namespace(ns).Get(context.Background(), "broken", metav1.GetOptions{})
	conds, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
	for _, c := range conds {
		if m := c.(map[string]interface{}); m["reason"] == "InvalidSpec" {
			return
		}
	}
	t.Error("no InvalidSpec condition for an object with no model")
}

var _ = fmt.Sprintf

// The latency half of the service objective. A measurement inside the target satisfies it; one outside
// must fail the condition and name both numbers, because "objective missed" without the numbers is a
// message nobody can act on.
func TestServiceObjectiveJudgesTheRecordedLatency(t *testing.T) {
	for _, tc := range []struct {
		name       string
		p95        int64
		objective  int64
		wantState  string
		wantReason string
	}{
		{"within", 400, 2000, "True", "WithinObjective"},
		{"over", 3000, 2000, "False", "LatencyExceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obj := capacityObject("qwen-small", 1, 1, 1, api.BackendVLLM)
			spec := obj.Object["spec"].(map[string]interface{})
			so := spec["serviceObjective"].(map[string]interface{})
			so["p95LatencyMs"] = tc.objective
			// The measurement is written by the bench tool; here it is pre-set, which is what the controller
			// sees after a run.
			obj.Object["status"] = map[string]interface{}{
				"service": map[string]interface{}{
					"measurement": map[string]interface{}{"p95Ms": tc.p95, "withinObjective": false},
				},
			}
			dyn := newDynamic(obj)
			kube := fake.NewSimpleClientset(&appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{Name: "qwen-small", Namespace: ns},
				Spec:       appsv1.DeploymentSpec{Replicas: ptr.To(int32(1))},
				Status:     appsv1.DeploymentStatus{ReadyReplicas: 1, Replicas: 1},
			})
			r := newReconciler(kube, dyn, 4)
			if err := r.Reconcile(context.Background(), ns, "qwen-small"); err != nil {
				t.Fatalf("Reconcile: %v", err)
			}
			u, _ := dyn.Resource(api.GVR).Namespace(ns).Get(context.Background(), "qwen-small", metav1.GetOptions{})
			conds, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
			for _, c := range conds {
				m := c.(map[string]interface{})
				if m["type"] != api.CondServiceGoal {
					continue
				}
				if m["status"] != tc.wantState || m["reason"] != tc.wantReason {
					t.Errorf("ServiceObjectiveMet = %v/%v, want %v/%v (%v)", m["status"], m["reason"], tc.wantState, tc.wantReason, m["message"])
				}
				if !strings.Contains(m["message"].(string), "p95") {
					t.Errorf("the condition does not name the measurement: %v", m["message"])
				}
				return
			}
			t.Error("no ServiceObjectiveMet condition")
		})
	}
}

// failingBackend is a backend whose teardown fails, which is the case the finalizer exists to handle: an
// object whose resources were NOT removed must not be forgotten, or its capacity becomes an orphan that
// nothing points at and nothing cleans up.
type failingBackend struct {
	deletes int
	err     error
}

func (f *failingBackend) Name() string { return "vllm" }
func (f *failingBackend) Ensure(context.Context, backend.Request) (backend.State, error) {
	return backend.State{Phase: "Provisioning"}, nil
}
func (f *failingBackend) Delete(context.Context, backend.Request) error {
	f.deletes++
	return f.err
}

func TestDeletionKeepsTheFinalizerWhenTeardownFails(t *testing.T) {
	obj := capacityObject("qwen-small", 1, 1, 1, api.BackendVLLM)
	obj.SetFinalizers([]string{api.Finalizer})
	now := metav1.Now()
	obj.SetDeletionTimestamp(&now)
	dyn := newDynamic(obj)

	failing := &failingBackend{err: fmt.Errorf("the API server refused the delete")}
	r := &Reconciler{Dynamic: dyn, Adapters: Adapters{VLLM: failing}, Now: func() time.Time { return time.Now().UTC() }}

	err := r.Reconcile(context.Background(), ns, "qwen-small")
	if err == nil {
		t.Fatal("a failed teardown must be reported, not swallowed: the caller has to retry it")
	}
	if failing.deletes != 1 {
		t.Errorf("Delete called %d times, want 1", failing.deletes)
	}
	u, gerr := dyn.Resource(api.GVR).Namespace(ns).Get(context.Background(), "qwen-small", metav1.GetOptions{})
	if gerr != nil {
		t.Fatalf("the object vanished although teardown failed: %v", gerr)
	}
	found := false
	for _, f := range u.GetFinalizers() {
		if f == api.Finalizer {
			found = true
		}
	}
	if !found {
		t.Error("the finalizer was released although the backend was not removed: the capacity is now an orphan")
	}
	conds, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
	sawFailure := false
	for _, c := range conds {
		m := c.(map[string]interface{})
		if m["type"] == api.CondDeleted && m["status"] == "False" && m["reason"] == "DeleteFailed" {
			sawFailure = true
		}
	}
	if !sawFailure {
		t.Error("no DeleteFailed condition: a failed compensation must be visible on the object")
	}
}
