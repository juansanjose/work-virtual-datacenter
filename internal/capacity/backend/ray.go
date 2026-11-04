package backend

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/yaml"
)

// The second adapter: Ray Serve through KubeRay, behind the same Request/State contract as vLLM.
//
// What differs is only the shape of the resources, and that is the point of the seam: the consumer's
// InferenceCapacity does not change, the controller's reconcile does not change, and the status a consumer
// reads does not change. The adapter owns the whole difference.
//
// The image is the Ray ML image because Ray Serve needs the Python stack it serves with; installing it at
// runtime through `runtime_env.pip` would make every cold start depend on PyPI being reachable in the
// middle of a reconcile.
var RayServiceGVR = schema.GroupVersionResource{Group: "ray.io", Version: "v1", Resource: "rayservices"}

const (
	// rayproject/ray:2.47.1-gpu, pinned by digest below. This image ships Ray and the Serve stack but not
	// a model runtime, and no ray-ml GPU tag exists for this release, so the app installs its two
	// dependencies through runtime_env and that cost is measured rather than assumed.
	RayImage = "rayproject/ray@sha256:fa930c82a318f4e6d5da3041b757e0c8fab20a53813af9c65d058c4f3ea12c92"
	rayPort  = 8000
)

// RayServeApp is the Serve application the RayService runs. It is carried here rather than in a ConfigMap
// someone edits, so the adapter that creates the ConfigMap and the code that runs inside it cannot drift
// apart.
const RayServeApp = `"""A Ray Serve deployment that answers the OpenAI chat shape on the GPU.

Kept deliberately small: the point of this path is that the *contract* drives a different backend, so the
app must be obviously correct rather than clever. It loads the model with transformers, generates
greedily, and answers /v1/chat/completions and /v1/models so the same probe works against both backends.
"""

import os

from fastapi import FastAPI
from ray import serve
from transformers import pipeline

MODEL = os.environ.get("SERVED_MODEL_PATH", "Qwen/Qwen2.5-0.5B-Instruct")
SERVED_NAME = os.environ.get("SERVED_NAME", "ray-model")

app = FastAPI()


@serve.deployment(num_replicas=1, ray_actor_options={"num_gpus": 1})
@serve.ingress(app)
class Capacity:
    def __init__(self):
        # Loaded once per replica, on the GPU, at startup: a lazy load would make the first request look
        # like a timeout.
        self.pipe = pipeline("text-generation", model=MODEL, device=0)

    @app.get("/v1/models")
    def models(self):
        return {"object": "list", "data": [{"id": SERVED_NAME, "object": "model"}]}

    @app.get("/health")
    def health(self):
        return {"status": "ok"}

    @app.post("/v1/chat/completions")
    def completions(self, body: dict):
        prompt = "".join(m.get("content", "") for m in body.get("messages", []))
        max_new = int(body.get("max_tokens", 32))
        out = self.pipe(prompt, max_new_tokens=max_new, do_sample=False)[0]["generated_text"]
        text = out[len(prompt):].strip() if out.startswith(prompt) else out.strip()
        return {
            "id": "chatcmpl-ray",
            "object": "chat.completion",
            "model": SERVED_NAME,
            "choices": [{"index": 0, "message": {"role": "assistant", "content": text},
                         "finish_reason": "stop"}],
            "usage": {"completion_tokens": len(text.split())},
        }


serve_app = Capacity.bind()
`

// Ray drives capacity through a RayService: KubeRay owns the Ray cluster, Ray Serve owns the HTTP surface.
type Ray struct {
	Dynamic dynamic.Interface
	Kube    kubernetes.Interface
	// GPUAvailable is the same capacity function the vLLM adapter uses, so "not enough capacity" means the
	// same thing whichever backend was chosen.
	GPUAvailable func(ctx context.Context, nodeSelector map[string]string, need int, exclude map[string]string) (int, error)
	Image        string
}

func (r *Ray) Name() string { return "ray" }

func (r *Ray) image() string {
	if r.Image != "" {
		return r.Image
	}
	return RayImage
}

func rayConfigMapName(req Request) string { return req.Name + "-serve-app" }

// Ensure is idempotent in the same way the vLLM adapter is: create what is missing, update only the fields
// this adapter owns, and report what actually exists.
func (r *Ray) Ensure(ctx context.Context, req Request) (State, error) {
	ns := req.Namespace
	if ns == "" {
		ns = "default"
	}
	if req.Replicas == 0 {
		if err := r.scale(ctx, ns, req, 0); err != nil {
			return State{Phase: "Degraded", Message: err.Error()}, err
		}
		return State{Phase: "Ready", Ready: 0, Desired: 0, Message: "scaled to zero"}, nil
	}

	if r.GPUAvailable != nil {
		exclude := map[string]string{"inference.vdc.example.com/capacity": req.Name}
		got, err := r.GPUAvailable(ctx, req.NodeSelector, req.Replicas*req.GPUPerWorker, exclude)
		if err != nil {
			return State{Phase: "Degraded", Message: fmt.Sprintf("cannot count available GPUs: %v", err)}, err
		}
		if got < req.Replicas*req.GPUPerWorker {
			return State{
				Phase:   "InsufficientCapacity",
				Desired: req.Replicas,
				Message: fmt.Sprintf("requested %d GPU(s) for %d worker(s), %d available on nodes matching %v",
					req.Replicas*req.GPUPerWorker, req.Replicas, got, selectorString(req.NodeSelector)),
			}, nil
		}
	}

	if err := r.ensureConfigMap(ctx, ns, req); err != nil {
		return State{Phase: "Degraded", Message: err.Error()}, err
	}
	if err := r.ensureRayService(ctx, ns, req); err != nil {
		return State{Phase: "Degraded", Message: err.Error()}, err
	}
	return r.Observe(ctx, req)
}

func (r *Ray) ensureConfigMap(ctx context.Context, ns string, req Request) error {
	desired := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      rayConfigMapName(req),
			Namespace: ns,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by":       "inference-capacity-controller",
				"inference.vdc.example.com/capacity": req.Name,
			},
		},
		Data: map[string]string{"app.py": RayServeApp},
	}
	existing, err := r.Kube.CoreV1().ConfigMaps(ns).Get(ctx, desired.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = r.Kube.CoreV1().ConfigMaps(ns).Create(ctx, desired, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if existing.Data["app.py"] != desired.Data["app.py"] {
		existing.Data = desired.Data
		_, err = r.Kube.CoreV1().ConfigMaps(ns).Update(ctx, existing, metav1.UpdateOptions{})
	}
	return err
}

func (r *Ray) ensureRayService(ctx context.Context, ns string, req Request) error {
	desired := r.desiredRayService(ns, req)
	res := r.Dynamic.Resource(RayServiceGVR).Namespace(ns)

	existing, err := res.Get(ctx, req.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = res.Create(ctx, desired, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	// Only the replicas this adapter owns are reconciled in place; everything else in a RayService is
	// KubeRay's to manage, and rewriting it would fight the operator.
	current, _, _ := unstructured.NestedString(existing.Object, "spec", "serveConfigV2")
	wantCfg := desired.Object["spec"].(map[string]interface{})["serveConfigV2"].(string)
	if current == wantCfg {
		return nil
	}
	_ = unstructured.SetNestedField(existing.Object, desired.Object["spec"].(map[string]interface{})["serveConfigV2"],
		"spec", "serveConfigV2")
	_, err = res.Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

// workerReplicas reads rayClusterConfig.workerGroupSpecs[0].replicas.
//
// It exists because unstructured.NestedInt64(obj, ..., "workerGroupSpecs", "0", ...) does not work: the
// field is a list, so the next path element must be an int index, and a string "0" is looked up as a map
// key and quietly reported as not found. The first version of this adapter did exactly that, which made
// Observe report zero desired workers forever and made scale() a no-op that returned nil.
func workerReplicas(u *unstructured.Unstructured) (int64, bool) {
	specs, found, err := unstructured.NestedSlice(u.Object, "spec", "rayClusterConfig", "workerGroupSpecs")
	if err != nil || !found || len(specs) == 0 {
		return 0, false
	}
	m, ok := specs[0].(map[string]interface{})
	if !ok {
		return 0, false
	}
	v, found, err := unstructured.NestedInt64(m, "replicas")
	if err != nil {
		return 0, false
	}
	return v, found
}

func setWorkerReplicas(u *unstructured.Unstructured, n int64) error {
	specs, found, err := unstructured.NestedSlice(u.Object, "spec", "rayClusterConfig", "workerGroupSpecs")
	if err != nil || !found || len(specs) == 0 {
		return fmt.Errorf("the RayService has no worker group to scale")
	}
	m, ok := specs[0].(map[string]interface{})
	if !ok {
		return fmt.Errorf("the first worker group is not an object")
	}
	if err := unstructured.SetNestedField(m, n, "replicas"); err != nil {
		return err
	}
	if n == 0 {
		_ = unstructured.SetNestedField(m, int64(0), "minReplicas")
	}
	specs[0] = m
	return unstructured.SetNestedSlice(u.Object, specs, "spec", "rayClusterConfig", "workerGroupSpecs")
}

func (r *Ray) desiredRayService(ns string, req Request) *unstructured.Unstructured {
	serveConfig := fmt.Sprintf(`applications:
  - name: capacity
    import_path: app:serve_app
    runtime_env:
      pip:
        - transformers==4.46.3
        - torch==2.5.1
      env_vars:
        SERVED_NAME: %q
        SERVED_MODEL_PATH: %q
`, req.ServedName, req.Model)

	gpu := int64(req.GPUPerWorker)
	obj := map[string]interface{}{
		"apiVersion": "ray.io/v1",
		"kind":       "RayService",
		"metadata": map[string]interface{}{
			"name":      req.Name,
			"namespace": ns,
			"labels": map[string]interface{}{
				"app.kubernetes.io/managed-by":       "inference-capacity-controller",
				"inference.vdc.example.com/capacity": req.Name,
				"inference.vdc.example.com/backend":  "ray",
			},
		},
		"spec": map[string]interface{}{
			"serveConfigV2": serveConfig,
			"rayClusterConfig": map[string]interface{}{
				"rayVersion": "2.47.1",
				"headGroupSpec": map[string]interface{}{
					"rayStartParams": map[string]interface{}{"dashboard-host": "0.0.0.0"},
					"template": map[string]interface{}{
						"metadata": map[string]interface{}{
							"labels": map[string]interface{}{
								"inference.vdc.example.com/capacity": req.Name,
								"inference.vdc.example.com/backend":  "ray",
							},
						},
						"spec": map[string]interface{}{
							"containers": []interface{}{map[string]interface{}{
								"name":  "ray-head",
								"image": r.image(),
								"ports": []interface{}{
									map[string]interface{}{"containerPort": int64(6379), "name": "gcs"},
									map[string]interface{}{"containerPort": int64(8265), "name": "dashboard"},
									map[string]interface{}{"containerPort": int64(rayPort), "name": "serve"},
								},
								"resources": map[string]interface{}{
									"requests": map[string]interface{}{"cpu": "1", "memory": "4Gi"},
									"limits":   map[string]interface{}{"cpu": "2", "memory": "8Gi"},
								},
								"readinessProbe": map[string]interface{}{
									// KubeRay's default probe for a Serve worker requires the Serve HTTP proxy on
									// localhost:8000, which only exists once Serve is deployed, which KubeRay only
									// does once the worker is ready. That deadlock is why this is set explicitly:
									// the pod is ready when its raylet is up, and whether the *application* serves
									// is judged from the RayService's own Ready condition.
									"exec": map[string]interface{}{
										"command": []interface{}{"bash", "-c",
											"wget --tries 1 -T 2 -q -O- http://localhost:52365/api/local_raylet_healthz | grep success"},
									},
									"initialDelaySeconds": int64(10),
									"periodSeconds":       int64(5),
									"timeoutSeconds":      int64(3),
									"failureThreshold":    int64(3),
								},
								"volumeMounts": []interface{}{map[string]interface{}{
									// Mounted as a single file into Ray's working directory, which is what
									// `import_path: app:serve_app` imports. Ray Serve refuses a container path in
									// runtime_env.working_dir (it wants a remote URI), so the module is placed where
									// the interpreter already looks instead.
									"name": "serve-app", "mountPath": "/home/ray/app.py", "subPath": "app.py",
								}},
							}},
							"volumes": []interface{}{map[string]interface{}{
								"name":      "serve-app",
								"configMap": map[string]interface{}{"name": rayConfigMapName(req)},
							}},
						},
					},
				},
				"workerGroupSpecs": []interface{}{map[string]interface{}{
					"groupName":      "gpu",
					"replicas":       int64(req.Replicas),
					"minReplicas":    int64(0),
					"maxReplicas":    int64(req.Replicas),
					"rayStartParams": map[string]interface{}{},
					"template": map[string]interface{}{
						"metadata": map[string]interface{}{
							"labels": map[string]interface{}{
								"inference.vdc.example.com/capacity": req.Name,
								"inference.vdc.example.com/backend":  "ray",
							},
						},
						"spec": map[string]interface{}{
							"nodeSelector": toInterfaceMap(req.NodeSelector),
							"containers": []interface{}{map[string]interface{}{
								"name":  "ray-worker",
								"image": r.image(),
								"resources": map[string]interface{}{
									"requests": map[string]interface{}{
										"cpu": "1", "memory": "4Gi", "nvidia.com/gpu": gpu,
									},
									"limits": map[string]interface{}{
										"cpu": "2", "memory": "8Gi", "nvidia.com/gpu": gpu,
									},
								},
								"readinessProbe": map[string]interface{}{
									// KubeRay's default probe for a Serve worker requires the Serve HTTP proxy on
									// localhost:8000, which only exists once Serve is deployed, which KubeRay only
									// does once the worker is ready. That deadlock is why this is set explicitly:
									// the pod is ready when its raylet is up, and whether the *application* serves
									// is judged from the RayService's own Ready condition.
									"exec": map[string]interface{}{
										"command": []interface{}{"bash", "-c",
											"wget --tries 1 -T 2 -q -O- http://localhost:52365/api/local_raylet_healthz | grep success"},
									},
									"initialDelaySeconds": int64(10),
									"periodSeconds":       int64(5),
									"timeoutSeconds":      int64(3),
									"failureThreshold":    int64(3),
								},
								"volumeMounts": []interface{}{map[string]interface{}{
									// Mounted as a single file into Ray's working directory, which is what
									// `import_path: app:serve_app` imports. Ray Serve refuses a container path in
									// runtime_env.working_dir (it wants a remote URI), so the module is placed where
									// the interpreter already looks instead.
									"name": "serve-app", "mountPath": "/home/ray/app.py", "subPath": "app.py",
								}},
							}},
							"volumes": []interface{}{map[string]interface{}{
								"name":      "serve-app",
								"configMap": map[string]interface{}{"name": rayConfigMapName(req)},
							}},
						},
					},
				}},
			},
		},
	}
	return &unstructured.Unstructured{Object: obj}
}

// Observe reads KubeRay's own conditions. A RayService reports SReady / Ready; the adapter does not
// reimplement readiness, it translates it, so the controller's vocabulary stays one vocabulary.
func (r *Ray) Observe(ctx context.Context, req Request) (State, error) {
	ns := req.Namespace
	if ns == "" {
		ns = "default"
	}
	u, err := r.Dynamic.Resource(RayServiceGVR).Namespace(ns).Get(ctx, req.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return State{Phase: "Pending", Message: "RayService does not exist"}, nil
	}
	if err != nil {
		return State{Phase: "Degraded", Message: err.Error()}, err
	}
	desired := int64(req.Replicas)
	if v, found := workerReplicas(u); found {
		desired = v
	}
	conds, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
	serveReady, clusterReady := "", ""
	for _, c := range conds {
		m, ok := c.(map[string]interface{})
		if !ok {
			continue
		}
		typ, _ := m["type"].(string)
		st, _ := m["status"].(string)
		switch typ {
		case "Ready":
			serveReady = st
		case "HeadPodRunningAndReady":
			clusterReady = st
		}
	}
	st := State{
		Desired:   int(desired),
		Endpoint:  fmt.Sprintf("http://%s-serve-svc.%s.svc:%d/v1", req.Name, ns, rayPort),
		Simulated: false,
	}
	switch {
	case desired == 0:
		st.Phase, st.Message = "Ready", "scaled to zero"
	case serveReady == "True":
		st.Phase, st.Ready = "Ready", int(desired)
		st.Message = "Ray Serve reports its application ready"
	case clusterReady == "True" || serveReady == "False":
		st.Phase = "Provisioning"
		st.Message = "the Ray cluster is up; waiting for the Serve application"
	default:
		st.Phase = "Pending"
		st.Message = "waiting for the Ray cluster"
	}
	return st, nil
}

func (r *Ray) scale(ctx context.Context, ns string, req Request, n int) error {
	res := r.Dynamic.Resource(RayServiceGVR).Namespace(ns)
	u, err := res.Get(ctx, req.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	cur, found := workerReplicas(u)
	if found && int(cur) == n {
		return nil
	}
	if err := setWorkerReplicas(u, int64(n)); err != nil {
		return err
	}
	_, err = res.Update(ctx, u, metav1.UpdateOptions{})
	return err
}

func (r *Ray) Delete(ctx context.Context, req Request) error {
	ns := req.Namespace
	if ns == "" {
		ns = "default"
	}
	pol := metav1.DeletePropagationBackground
	if err := r.Dynamic.Resource(RayServiceGVR).Namespace(ns).Delete(ctx, req.Name,
		metav1.DeleteOptions{PropagationPolicy: &pol}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err := r.Kube.CoreV1().ConfigMaps(ns).Delete(ctx, rayConfigMapName(req),
		metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

func toInterfaceMap(m map[string]string) map[string]interface{} {
	out := map[string]interface{}{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

var _ = yaml.Marshal
