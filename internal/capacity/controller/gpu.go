package controller

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// GPUAvailable answers the only capacity question that matters before a deployment is created: how many
// GPUs can a request of `need` still get on nodes matching the selector?
//
// It counts what the cluster *advertises* minus what pods already hold, rather than trusting a
// configured number. A controller that assumed a GPU existed would create Deployments that sit Pending,
// which looks like slowness and is actually a refusal nobody recorded.
//
// Two details that keep the answer honest:
//
//   - pods in a terminal phase hold nothing, so they are not counted
//   - pods labelled with the requesting capacity (`exclude`) are not counted against it, otherwise a
//     request would be refused because it is already running, and every reconcile after the first would
//     report insufficient capacity for capacity that exists
func GPUAvailable(kube kubernetes.Interface) func(ctx context.Context, nodeSelector map[string]string, need int, exclude map[string]string) (int, error) {
	return func(ctx context.Context, nodeSelector map[string]string, need int, exclude map[string]string) (int, error) {
		nodes, err := kube.CoreV1().Nodes().List(ctx, metav1.ListOptions{LabelSelector: labelSelector(nodeSelector)})
		if err != nil {
			return 0, fmt.Errorf("list nodes: %w", err)
		}
		if len(nodes.Items) == 0 {
			return 0, nil
		}
		nodeNames := map[string]bool{}
		total := 0
		for _, n := range nodes.Items {
			nodeNames[n.Name] = true
			if q, ok := n.Status.Allocatable["nvidia.com/gpu"]; ok {
				total += int(q.Value())
			}
		}

		pods, err := kube.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
		if err != nil {
			return 0, fmt.Errorf("list pods: %w", err)
		}
		used := 0
		for i := range pods.Items {
			p := pods.Items[i]
			if p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed {
				continue
			}
			// Unscheduled pods still hold a claim on capacity in the sense that matters here: they are
			// asking for a GPU and have not been given one yet.
			if p.Spec.NodeName != "" && !nodeNames[p.Spec.NodeName] {
				continue
			}
			if matchesAll(p.Labels, exclude) {
				continue
			}
			for _, c := range p.Spec.Containers {
				if q, ok := c.Resources.Limits["nvidia.com/gpu"]; ok {
					used += int(q.Value())
				}
			}
		}
		available := total - used
		if available < 0 {
			available = 0
		}
		_ = need // reported by the caller, not needed to compute the answer
		return available, nil
	}
}

func labelSelector(m map[string]string) string {
	out := ""
	for k, v := range m {
		if out != "" {
			out += ","
		}
		out += k + "=" + v
	}
	return out
}

func matchesAll(labels, want map[string]string) bool {
	if len(want) == 0 {
		return false
	}
	for k, v := range want {
		if labels[k] != v {
			return false
		}
	}
	return true
}
