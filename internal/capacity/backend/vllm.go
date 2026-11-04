package backend

import (
	"context"
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
)

// Image and model are pinned rather than parameterised: this adapter has been validated with exactly
// one image digest and one model, and a controller that accepts anything would let a typo pull a
// different engine. Widening this is a deliberate change with a digest to go with it.
const (
	VLLMImage    = "vllm/vllm-openai@sha256:47a9896f86818fea323b2d38082758c62d9a0155d6fe6c4dbd7d735c556f680a"
	vllmPortName = "http"
	vllmPort     = 8000
)

// VLLM serves the model directly, one Deployment and one Service per capacity request.
//
// The reconciliation is compare-then-write on the fields this adapter owns, not a blind Update: a
// controller that overwrites the whole object would fight anything else that touches it (a mutating
// webhook, a defaulted field, a manual annotation) and would report a change on every pass.
type VLLM struct {
	Kube kubernetes.Interface
	// GPUAvailable reports how many GPUs a request needing n GPUs on these nodes can actually get. It is
	// a field so the capacity decision is testable without inventing a cluster.
	GPUAvailable func(ctx context.Context, nodeSelector map[string]string, need int, exclude map[string]string) (int, error)
}

func (v *VLLM) Name() string { return "vllm" }

func deployName(req Request) string  { return req.Name }
func serviceName(req Request) string { return req.Name }

// Ensure is idempotent: the same request applied twice leaves one Deployment and one Service.
func (v *VLLM) Ensure(ctx context.Context, req Request) (State, error) {
	ns := req.Namespace
	if ns == "" {
		ns = "default"
	}
	if req.Replicas == 0 {
		// Scaled to zero is a real request: capacity withdrawn on purpose, not an error.
		if err := v.scale(ctx, ns, req, 0); err != nil {
			return State{Phase: "Degraded", Message: err.Error()}, err
		}
		return State{Phase: "Ready", Ready: 0, Desired: 0, Message: "scaled to zero"}, nil
	}

	// Capacity is checked before anything is created. "Insufficient" has to be a condition a consumer can
	// read, never a Deployment that silently stays Pending forever.
	if v.GPUAvailable != nil {
		exclude := map[string]string{"inference.vdc.example.com/capacity": req.Name}
		got, err := v.GPUAvailable(ctx, req.NodeSelector, req.Replicas*req.GPUPerWorker, exclude)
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

	desired, err := v.desiredDeployment(req)
	if err != nil {
		return State{Phase: "Degraded", Message: err.Error()}, err
	}

	existing, err := v.Kube.AppsV1().Deployments(ns).Get(ctx, deployName(req), metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		if _, err := v.Kube.AppsV1().Deployments(ns).Create(ctx, desired, metav1.CreateOptions{}); err != nil {
			return State{Phase: "Degraded", Message: err.Error()}, err
		}
	case err != nil:
		return State{Phase: "Degraded", Message: err.Error()}, err
	default:
		if changed := mergeDeployment(existing, desired); changed {
			if _, err := v.Kube.AppsV1().Deployments(ns).Update(ctx, existing, metav1.UpdateOptions{}); err != nil {
				return State{Phase: "Degraded", Message: err.Error()}, err
			}
		}
	}

	if _, err := v.Kube.CoreV1().Services(ns).Get(ctx, serviceName(req), metav1.GetOptions{}); apierrors.IsNotFound(err) {
		if _, err := v.Kube.CoreV1().Services(ns).Create(ctx, v.desiredService(req), metav1.CreateOptions{}); err != nil {
			return State{Phase: "Degraded", Message: err.Error()}, err
		}
	} else if err != nil {
		return State{Phase: "Degraded", Message: err.Error()}, err
	}

	return v.Observe(ctx, req)
}

// Observe reports the backend's own view, so status is derived from what exists rather than from what
// the last write intended.
func (v *VLLM) Observe(ctx context.Context, req Request) (State, error) {
	ns := req.Namespace
	if ns == "" {
		ns = "default"
	}
	d, err := v.Kube.AppsV1().Deployments(ns).Get(ctx, deployName(req), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return State{Phase: "Pending", Message: "deployment does not exist"}, nil
	}
	if err != nil {
		return State{Phase: "Degraded", Message: err.Error()}, err
	}
	ready := int(d.Status.ReadyReplicas)
	desired := int(ptr.Deref(d.Spec.Replicas, 0))
	st := State{
		Ready:    ready,
		Desired:  desired,
		Endpoint: fmt.Sprintf("http://%s.%s.svc:%d/v1", serviceName(req), ns, vllmPort),
	}
	switch {
	case desired == 0:
		st.Phase = "Ready"
		st.Message = "scaled to zero"
	case ready >= desired:
		st.Phase = "Ready"
	case d.Status.UnavailableReplicas > 0 || d.Status.Replicas > 0:
		st.Phase = "Provisioning"
		st.Message = fmt.Sprintf("%d of %d worker(s) ready", ready, desired)
	default:
		st.Phase = "Pending"
	}
	return st, nil
}

func (v *VLLM) Delete(ctx context.Context, req Request) error {
	ns := req.Namespace
	if ns == "" {
		ns = "default"
	}
	// Delete, in the order that does not leave a Service pointing at nothing.
	pol := metav1.DeletePropagationBackground
	if err := v.Kube.AppsV1().Deployments(ns).Delete(ctx, deployName(req),
		metav1.DeleteOptions{PropagationPolicy: &pol}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err := v.Kube.CoreV1().Services(ns).Delete(ctx, serviceName(req),
		metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

func (v *VLLM) scale(ctx context.Context, ns string, req Request, n int) error {
	d, err := v.Kube.AppsV1().Deployments(ns).Get(ctx, deployName(req), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if ptr.Deref(d.Spec.Replicas, 0) == int32(n) {
		return nil
	}
	d.Spec.Replicas = ptr.To(int32(n))
	_, err = v.Kube.AppsV1().Deployments(ns).Update(ctx, d, metav1.UpdateOptions{})
	return err
}

func (v *VLLM) desiredDeployment(req Request) (*appsv1.Deployment, error) {
	mem, err := resource.ParseQuantity(req.Memory)
	if err != nil {
		return nil, fmt.Errorf("resources.memory %q: %w", req.Memory, err)
	}
	cpu, err := resource.ParseQuantity(req.CPU)
	if err != nil {
		return nil, fmt.Errorf("resources.cpu %q: %w", req.CPU, err)
	}
	gpu := resource.MustParse("1")

	labels := map[string]string{
		"app":                                req.Name,
		"app.kubernetes.io/managed-by":       "inference-capacity-controller",
		"inference.vdc.example.com/capacity": req.Name,
		"inference.vdc.example.com/backend":  "vllm",
	}

	pod := corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{Labels: labels},
		Spec: corev1.PodSpec{
			// The node selector carries the topology constraint from the contract; it is not a cluster
			// convention baked into the controller.
			NodeSelector: req.NodeSelector,
			Containers: []corev1.Container{{
				Name:  "vllm",
				Image: VLLMImage,
				Args: []string{
					"--model", req.Model,
					"--served-model-name", req.ServedName,
					"--max-model-len", "2048",
					// Below 1.0 because the T4 is also the VM's display device.
					"--gpu-memory-utilization", "0.60",
				},
				Ports: []corev1.ContainerPort{{Name: vllmPortName, ContainerPort: vllmPort}},
				Env:   []corev1.EnvVar{{Name: "HF_HOME", Value: "/models"}},
				Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{
						corev1.ResourceCPU:    cpu,
						corev1.ResourceMemory: mem,
					},
					Limits: corev1.ResourceList{
						corev1.ResourceCPU:    cpu,
						corev1.ResourceMemory: mem,
						"nvidia.com/gpu":      gpu,
					},
				},
				// Readiness is the only signal that means capacity: a running container still loading
				// weights is not serving.
				ReadinessProbe: &corev1.Probe{
					ProbeHandler: corev1.ProbeHandler{
						HTTPGet: &corev1.HTTPGetAction{Path: "/health", Port: intstr.FromString(vllmPortName)},
					},
					InitialDelaySeconds: 20,
					PeriodSeconds:       5,
					TimeoutSeconds:      3,
					FailureThreshold:    60,
				},
				VolumeMounts: []corev1.VolumeMount{{Name: "hf-cache", MountPath: "/models"}},
			}},
			Volumes: []corev1.Volume{{
				Name: "hf-cache",
				VolumeSource: corev1.VolumeSource{
					EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: ptr.To(resource.MustParse("8Gi"))},
				},
			}},
		},
	}

	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: deployName(req), Namespace: req.Namespace, Labels: labels},
		Spec: appsv1.DeploymentSpec{
			Replicas: ptr.To(int32(req.Replicas)),
			// The GPU is a singleton: a rolling update would ask for a second nvidia.com/gpu while the old
			// pod holds the only one, and the new pod would wait forever.
			Strategy: appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": req.Name}},
			Template: pod,
		},
	}, nil
}

func (v *VLLM) desiredService(req Request) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name: serviceName(req), Namespace: req.Namespace,
			Labels: map[string]string{"app": req.Name, "app.kubernetes.io/managed-by": "inference-capacity-controller"},
		},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{"app": req.Name},
			Ports:    []corev1.ServicePort{{Name: vllmPortName, Port: vllmPort, TargetPort: intstr.FromString(vllmPortName)}},
		},
	}
}

// mergeDeployment copies only the fields this adapter owns, and reports whether anything moved. It
// deliberately does not touch annotations, labels added by others, or the status subresource.
//
// The empty-containers case is not hypothetical: a Deployment that exists but was not created by this
// adapter (a leftover, a hand-written manifest, a test fixture) has no container to compare against, and
// indexing [0] on it panics -- which in a controller means a crash loop on one bad object, taking every
// other object's reconcile with it.
func mergeDeployment(existing, desired *appsv1.Deployment) bool {
	if len(existing.Spec.Template.Spec.Containers) == 0 || len(desired.Spec.Template.Spec.Containers) == 0 {
		existing.Spec.Template = desired.Spec.Template
		existing.Spec.Strategy = desired.Spec.Strategy
		if ptr.Deref(existing.Spec.Replicas, -1) != ptr.Deref(desired.Spec.Replicas, -2) {
			existing.Spec.Replicas = desired.Spec.Replicas
		}
		return true
	}
	changed := false
	if ptr.Deref(existing.Spec.Replicas, -1) != ptr.Deref(desired.Spec.Replicas, -2) {
		existing.Spec.Replicas = desired.Spec.Replicas
		changed = true
	}
	if existing.Spec.Template.Spec.Containers[0].Image != desired.Spec.Template.Spec.Containers[0].Image {
		existing.Spec.Template.Spec.Containers[0].Image = desired.Spec.Template.Spec.Containers[0].Image
		changed = true
	}
	if !equalArgs(existing.Spec.Template.Spec.Containers[0].Args, desired.Spec.Template.Spec.Containers[0].Args) {
		existing.Spec.Template.Spec.Containers[0].Args = desired.Spec.Template.Spec.Containers[0].Args
		changed = true
	}
	if !equalSelector(existing.Spec.Template.Spec.NodeSelector, desired.Spec.Template.Spec.NodeSelector) {
		existing.Spec.Template.Spec.NodeSelector = desired.Spec.Template.Spec.NodeSelector
		changed = true
	}
	return changed
}

func equalArgs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func equalSelector(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func selectorString(m map[string]string) string {
	if len(m) == 0 {
		return "any node"
	}
	parts := make([]string, 0, len(m))
	for k, v := range m {
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, ",")
}
