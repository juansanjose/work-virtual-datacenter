package backend

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func newRay(kube *fake.Clientset, objs ...runtime.Object) *Ray {
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{RayServiceGVR: "RayServiceList"},
		objs...)
	return &Ray{Dynamic: dyn, Kube: kube, GPUAvailable: enoughGPUs}
}

// The Ray path has to produce a RayService that actually references the app, the model and one GPU per
// worker. A test that only checked "a RayService exists" would pass with an empty serve config.
func TestRayEnsureCreatesAServiceThatReferencesTheApp(t *testing.T) {
	kube := fake.NewSimpleClientset()
	r := newRay(kube)
	ctx := context.Background()

	state, err := r.Ensure(ctx, req())
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if state.Phase != "Pending" && state.Phase != "Provisioning" {
		t.Errorf("phase = %q before the operator has done anything", state.Phase)
	}

	cm, err := kube.CoreV1().ConfigMaps("inference").Get(ctx, "qwen-small-serve-app", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("configmap: %v", err)
	}
	if !strings.Contains(cm.Data["app.py"], "/v1/chat/completions") {
		t.Error("the serve app does not answer the OpenAI chat path")
	}

	u, err := r.Dynamic.Resource(RayServiceGVR).Namespace("inference").Get(ctx, "qwen-small", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("rayservice: %v", err)
	}
	cfg, _, _ := unstructured.NestedString(u.Object, "spec", "serveConfigV2")
	for _, want := range []string{"app:serve_app", "SERVED_MODEL_PATH", "Qwen/Qwen2.5-0.5B-Instruct"} {
		if !strings.Contains(cfg, want) {
			t.Errorf("serve config is missing %q:\n%s", want, cfg)
		}
	}
	// Ray Serve refuses a container path in runtime_env.working_dir ("Expected URI but received path"),
	// so the module is mounted where the interpreter looks and working_dir is absent entirely.
	if strings.Contains(cfg, "working_dir") {
		t.Errorf("the serve config sets working_dir, which Ray Serve refuses for a local path:\n%s", cfg)
	}
	// and the app has to be reachable at the path Ray imports from
	specs2, _, _ := unstructured.NestedSlice(u.Object, "spec", "rayClusterConfig", "workerGroupSpecs")
	g := specs2[0].(map[string]interface{})
	ctrs, _, _ := unstructured.NestedSlice(g, "template", "spec", "containers")
	mounts, _, _ := unstructured.NestedSlice(ctrs[0].(map[string]interface{}), "volumeMounts")
	found := false
	for _, m := range mounts {
		mm := m.(map[string]interface{})
		if mm["mountPath"] == "/home/ray/app.py" && mm["subPath"] == "app.py" {
			found = true
		}
	}
	if !found {
		t.Errorf("the serve app is not mounted where Ray imports it: %v", mounts)
	}
	specs, _, _ := unstructured.NestedSlice(u.Object, "spec", "rayClusterConfig", "workerGroupSpecs")
	if len(specs) == 0 {
		t.Fatal("no worker group")
	}
	group := specs[0].(map[string]interface{})
	podSpec, _, _ := unstructured.NestedMap(group, "template", "spec")
	containers, _ := podSpec["containers"].([]interface{})
	if len(containers) == 0 {
		t.Fatal("the worker group has no container")
	}
	limits, _, _ := unstructured.NestedMap(containers[0].(map[string]interface{}), "resources", "limits")
	if limits["nvidia.com/gpu"] == nil {
		t.Errorf("the worker group does not request a GPU: %v", limits)
	}
	node, _, _ := unstructured.NestedStringMap(podSpec, "nodeSelector")
	if node["nvidia.com/gpu.product"] != "Tesla-T4" {
		t.Errorf("nodeSelector not carried through: %v", node)
	}
	if u.GetLabels()["inference.vdc.example.com/capacity"] != "qwen-small" {
		t.Error("the RayService is not labelled with the capacity it belongs to, so deletion cannot find it")
	}
}

func TestRayEnsureIsIdempotent(t *testing.T) {
	kube := fake.NewSimpleClientset()
	r := newRay(kube)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if _, err := r.Ensure(ctx, req()); err != nil {
			t.Fatalf("Ensure %d: %v", i, err)
		}
	}
	list, err := r.Dynamic.Resource(RayServiceGVR).Namespace("inference").List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("RayServices = %d after three reconciles, want 1", len(list.Items))
	}
	cms, _ := kube.CoreV1().ConfigMaps("inference").List(ctx, metav1.ListOptions{})
	if len(cms.Items) != 1 {
		t.Fatalf("ConfigMaps = %d, want 1", len(cms.Items))
	}
}

// The capacity refusal must be the same answer on this path as on the vLLM one: same words, same shape.
func TestRayRefusesWithoutCapacity(t *testing.T) {
	kube := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{RayServiceGVR: "RayServiceList"})
	r := &Ray{Dynamic: dyn, Kube: kube, GPUAvailable: func(context.Context, map[string]string, int, map[string]string) (int, error) {
		return 0, nil
	}}
	state, err := r.Ensure(context.Background(), req())
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if state.Phase != "InsufficientCapacity" {
		t.Fatalf("phase = %q, want InsufficientCapacity", state.Phase)
	}
	if !strings.Contains(state.Message, "0 available") {
		t.Errorf("the refusal must carry the numbers, got %q", state.Message)
	}
	if _, err := dyn.Resource(RayServiceGVR).Namespace("inference").Get(context.Background(), "qwen-small", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Error("a RayService was created despite the refusal")
	}
}

func TestRayScaleToZeroAndDelete(t *testing.T) {
	kube := fake.NewSimpleClientset()
	r := newRay(kube)
	ctx := context.Background()

	if _, err := r.Ensure(ctx, req()); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	zero := req()
	zero.Replicas = 0
	if _, err := r.Ensure(ctx, zero); err != nil {
		t.Fatalf("Ensure zero: %v", err)
	}
	u, _ := r.Dynamic.Resource(RayServiceGVR).Namespace("inference").Get(ctx, "qwen-small", metav1.GetOptions{})
	rep, found := workerReplicas(u)
	if !found || rep != 0 {
		t.Errorf("worker replicas = %d, want 0", rep)
	}

	if err := r.Delete(ctx, req()); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := r.Dynamic.Resource(RayServiceGVR).Namespace("inference").Get(ctx, "qwen-small", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Error("the RayService survived deletion")
	}
	if _, err := kube.CoreV1().ConfigMaps("inference").Get(ctx, "qwen-small-serve-app", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Error("the serve ConfigMap survived deletion")
	}
}

// Readiness is translated from KubeRay's own conditions, not guessed from a replica count.
func TestRayObserveTranslatesKubeRayConditions(t *testing.T) {
	svc := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "ray.io/v1", "kind": "RayService",
		"metadata": map[string]interface{}{"name": "qwen-small", "namespace": "inference"},
		"spec": map[string]interface{}{"rayClusterConfig": map[string]interface{}{
			"workerGroupSpecs": []interface{}{map[string]interface{}{"replicas": int64(1)}},
		}},
		"status": map[string]interface{}{"conditions": []interface{}{
			map[string]interface{}{"type": "HeadPodRunningAndReady", "status": "True"},
			map[string]interface{}{"type": "Ready", "status": "True"},
		}},
	}}
	r := newRay(fake.NewSimpleClientset(), svc)
	state, err := r.Observe(context.Background(), req())
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if state.Phase != "Ready" || state.Ready != 1 {
		t.Errorf("state = %+v, want Ready with 1", state)
	}
	if !strings.Contains(state.Endpoint, "-serve-svc") {
		t.Errorf("endpoint = %q, want the Ray Serve endpoint", state.Endpoint)
	}
}

// Selection now resolves ray to the adapter, and the plan's "two adapters" is a fact about this binary.
func TestBothAdaptersAreSelectable(t *testing.T) {
	vllm := &VLLM{Kube: fake.NewSimpleClientset(), GPUAvailable: enoughGPUs}
	ray := newRay(fake.NewSimpleClientset())
	sim := &Simulator{GPUPerNode: 1}

	if got, err := SelectBackend("ray", vllm, ray, sim); err != nil || got != ray {
		t.Errorf("ray = %v, %v; want the ray adapter", got, err)
	}
	if got, err := SelectBackend("auto", vllm, ray, sim); err != nil || got != vllm {
		t.Errorf("auto should prefer the path it knows best, got %v, %v", got, err)
	}
	var _ corev1.PodPhase
}
