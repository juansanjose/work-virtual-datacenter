package backend

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
)

func req() Request {
	return Request{
		Namespace:    "inference",
		Name:         "qwen-small",
		Model:        "Qwen/Qwen2.5-0.5B-Instruct",
		ServedName:   "qwen-small",
		Replicas:     1,
		GPUPerWorker: 1,
		Memory:       "12Gi",
		CPU:          "500m",
		NodeSelector: map[string]string{"nvidia.com/gpu.product": "Tesla-T4"},
		MaxReadySecs: 300,
	}
}

func enoughGPUs(_ context.Context, _ map[string]string, _ int, _ map[string]string) (int, error) {
	return 4, nil
}

// The deployment this backend writes has to be the deployment the platform was validated with: pinned by
// digest, Recreate because the GPU is a singleton, one GPU per worker, and a readiness probe on /health.
// A test that only checked "a deployment exists" would pass while any of those regressed.
func TestEnsureCreatesTheValidatedDeployment(t *testing.T) {
	kube := fake.NewSimpleClientset()
	v := &VLLM{Kube: kube, GPUAvailable: enoughGPUs}

	state, err := v.Ensure(context.Background(), req())
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if state.Phase != "Provisioning" && state.Phase != "Pending" {
		t.Fatalf("phase = %q, want Provisioning or Pending before anything is ready", state.Phase)
	}

	d, err := kube.AppsV1().Deployments("inference").Get(context.Background(), "qwen-small", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("deployment: %v", err)
	}
	if got := d.Spec.Template.Spec.Containers[0].Image; got != VLLMImage {
		t.Errorf("image = %q, want the pinned digest", got)
	}
	if d.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType {
		t.Errorf("strategy = %q, want Recreate: a rolling update deadlocks on a single GPU", d.Spec.Strategy.Type)
	}
	limit := d.Spec.Template.Spec.Containers[0].Resources.Limits["nvidia.com/gpu"]
	if limit.Value() != 1 {
		t.Errorf("gpu limit = %d, want 1", limit.Value())
	}
	if got := d.Spec.Template.Spec.NodeSelector["nvidia.com/gpu.product"]; got != "Tesla-T4" {
		t.Errorf("nodeSelector not carried through: %v", d.Spec.Template.Spec.NodeSelector)
	}
	probe := d.Spec.Template.Spec.Containers[0].ReadinessProbe
	if probe == nil || probe.HTTPGet == nil || probe.HTTPGet.Path != "/health" {
		t.Errorf("readiness probe must be /health, got %+v", probe)
	}
	if _, err := kube.CoreV1().Services("inference").Get(context.Background(), "qwen-small", metav1.GetOptions{}); err != nil {
		t.Errorf("service: %v", err)
	}
}

// Ensure is called on every reconcile, so the second call must not create a second deployment and must not
// rewrite an object that already matches. The update count is what distinguishes "idempotent" from
// "creates a duplicate with the same name".
func TestEnsureIsIdempotent(t *testing.T) {
	kube := fake.NewSimpleClientset()
	v := &VLLM{Kube: kube, GPUAvailable: enoughGPUs}
	ctx := context.Background()

	if _, err := v.Ensure(ctx, req()); err != nil {
		t.Fatalf("first Ensure: %v", err)
	}
	before, _ := kube.AppsV1().Deployments("inference").Get(ctx, "qwen-small", metav1.GetOptions{})

	if _, err := v.Ensure(ctx, req()); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
	list, err := kube.AppsV1().Deployments("inference").List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("deployments = %d, want 1", len(list.Items))
	}
	after, _ := kube.AppsV1().Deployments("inference").Get(ctx, "qwen-small", metav1.GetOptions{})
	if before.ResourceVersion != after.ResourceVersion {
		t.Errorf("the second Ensure updated an unchanged deployment (%s -> %s); it should be a no-op",
			before.ResourceVersion, after.ResourceVersion)
	}
}

// A spec change is applied by updating only the fields the adapter owns.
func TestEnsureAppliesAScale(t *testing.T) {
	kube := fake.NewSimpleClientset()
	v := &VLLM{Kube: kube, GPUAvailable: enoughGPUs}
	ctx := context.Background()

	if _, err := v.Ensure(ctx, req()); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	bigger := req()
	bigger.Replicas = 2
	if _, err := v.Ensure(ctx, bigger); err != nil {
		t.Fatalf("Ensure 2: %v", err)
	}
	d, _ := kube.AppsV1().Deployments("inference").Get(ctx, "qwen-small", metav1.GetOptions{})
	if ptr.Deref(d.Spec.Replicas, 0) != 2 {
		t.Errorf("replicas = %d, want 2", ptr.Deref(d.Spec.Replicas, 0))
	}
}

// Scaling to zero is a legitimate request (capacity withdrawn), not an error and not a deletion.
func TestEnsureScalesToZero(t *testing.T) {
	kube := fake.NewSimpleClientset()
	v := &VLLM{Kube: kube, GPUAvailable: enoughGPUs}
	ctx := context.Background()

	if _, err := v.Ensure(ctx, req()); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	zero := req()
	zero.Replicas = 0
	state, err := v.Ensure(ctx, zero)
	if err != nil {
		t.Fatalf("Ensure zero: %v", err)
	}
	if state.Phase != "Ready" || state.Ready != 0 {
		t.Errorf("state = %+v, want Ready with 0 ready", state)
	}
	d, _ := kube.AppsV1().Deployments("inference").Get(ctx, "qwen-small", metav1.GetOptions{})
	if ptr.Deref(d.Spec.Replicas, -1) != 0 {
		t.Errorf("replicas = %d, want 0", ptr.Deref(d.Spec.Replicas, 0))
	}
}

// The capacity refusal must happen before anything is created. A deployment that sits Pending is a
// refusal nobody can read; a condition is.
func TestEnsureRefusesWhenThereIsNoGPU(t *testing.T) {
	kube := fake.NewSimpleClientset()
	v := &VLLM{Kube: kube, GPUAvailable: func(context.Context, map[string]string, int, map[string]string) (int, error) {
		return 0, nil
	}}
	state, err := v.Ensure(context.Background(), req())
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if state.Phase != "InsufficientCapacity" {
		t.Fatalf("phase = %q, want InsufficientCapacity", state.Phase)
	}
	if state.Message == "" {
		t.Error("a refusal without a message is not actionable")
	}
	if _, err := kube.AppsV1().Deployments("inference").Get(context.Background(), "qwen-small", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("a deployment was created despite insufficient capacity (err = %v)", err)
	}
}

func TestDeleteRemovesEverythingAndToleratesAbsence(t *testing.T) {
	kube := fake.NewSimpleClientset()
	v := &VLLM{Kube: kube, GPUAvailable: enoughGPUs}
	ctx := context.Background()

	// Deleting something that was never created must succeed: a finalizer that fails on an absent object
	// blocks deletion forever.
	if err := v.Delete(ctx, req()); err != nil {
		t.Fatalf("Delete with nothing there: %v", err)
	}
	if _, err := v.Ensure(ctx, req()); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if err := v.Delete(ctx, req()); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := kube.AppsV1().Deployments("inference").Get(ctx, "qwen-small", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("deployment survived deletion")
	}
	if _, err := kube.CoreV1().Services("inference").Get(ctx, "qwen-small", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("service survived deletion")
	}
}

// Observe reports what exists, so status is derived rather than remembered.
func TestObserveReportsReadinessFromTheDeployment(t *testing.T) {
	d := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "qwen-small", Namespace: "inference"},
		Spec:       appsv1.DeploymentSpec{Replicas: ptr.To(int32(1))},
		Status:     appsv1.DeploymentStatus{ReadyReplicas: 1, Replicas: 1},
	}
	kube := fake.NewSimpleClientset(d)
	v := &VLLM{Kube: kube}
	state, err := v.Observe(context.Background(), req())
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if state.Phase != "Ready" || state.Ready != 1 {
		t.Errorf("state = %+v, want Ready 1", state)
	}
	if state.Endpoint == "" {
		t.Error("a ready capacity must report an endpoint")
	}
}

// The simulator must never look like measured capacity.
func TestSimulatorIsAlwaysLabelled(t *testing.T) {
	s := &Simulator{GPUPerNode: 1}
	state, err := s.Ensure(context.Background(), req())
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if !state.Simulated {
		t.Error("the simulator reported Simulated=false")
	}
	if s.Name() != "simulator" {
		t.Errorf("Name() = %q", s.Name())
	}
	// Two workers on a one-GPU simulated node is insufficient, and it must say so rather than pretend.
	big := req()
	big.Replicas = 2
	state, _ = s.Ensure(context.Background(), big)
	if state.Phase != "InsufficientCapacity" {
		t.Errorf("phase = %q, want InsufficientCapacity when the simulated node cannot fit two workers", state.Phase)
	}
}

// Selection: auto never silently picks the simulator, and a preference for a backend that is not present
// is an error rather than a quiet downgrade.
func TestSelectBackend(t *testing.T) {
	vllm := &VLLM{Kube: fake.NewSimpleClientset(), GPUAvailable: enoughGPUs}
	sim := &Simulator{GPUPerNode: 1}

	if got, err := SelectBackend("auto", vllm, nil, sim); err != nil || got != vllm {
		t.Errorf("auto = %v, %v; want the vllm adapter", got, err)
	}
	if got, err := SelectBackend("auto", nil, nil, sim); err == nil || got != nil {
		t.Errorf("auto with only a simulator must refuse, got %v, %v", got, err)
	}
	if _, err := SelectBackend("ray", vllm, nil, sim); err == nil {
		t.Error("asking for ray with no ray adapter must fail, not fall back")
	}
	if got, err := SelectBackend("simulator", vllm, nil, sim); err != nil || got != sim {
		t.Errorf("explicit simulator = %v, %v", got, err)
	}
}

// keep corev1 referenced for the label constants used above in other files
var _ = corev1.PodSucceeded
