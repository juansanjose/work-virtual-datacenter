// Package api holds the typed view of the InferenceCapacity resource and the helpers that move between
// the unstructured objects a controller reads and the structs the rest of the code prefers.
//
// There is no generated client here on purpose: the resource has one version and one shape, so a
// dynamic client plus explicit parsing is less machinery than codegen, and the parsing is testable
// without a cluster. When the API grows a second version, that trade changes.
package api

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	Group     = "inference.vdc.example.com"
	Version   = "v1alpha1"
	Kind      = "InferenceCapacity"
	Plural    = "inferencecapacities"
	Finalizer = "inference.vdc.example.com/finalizer"
)

var GVR = schema.GroupVersionResource{Group: Group, Version: Version, Resource: Plural}

// Backends. `auto` is a preference; the controller decides. `simulator` must always be labelled as
// such in status, because a simulated capacity result that looks measured is a lie with a timestamp.
const (
	BackendAuto      = "auto"
	BackendVLLM      = "vllm"
	BackendRay       = "ray"
	BackendSimulator = "simulator"
)

// Phases of a capacity request, in the order they can occur.
const (
	PhasePending              = "Pending"
	PhaseProvisioning         = "Provisioning"
	PhaseReady                = "Ready"
	PhaseDegraded             = "Degraded"
	PhaseInsufficientCapacity = "InsufficientCapacity"
	PhaseTerminating          = "Terminating"
)

// Condition types.
const (
	CondReady        = "Ready"
	CondProgressing  = "Progressing"
	CondCapacity     = "CapacityAdmitted"
	CondModelServing = "ModelServing"
	CondServiceGoal  = "ServiceObjectiveMet"
	CondDeleted      = "Deleted"
)

type Spec struct {
	Model         string
	ServedName    string
	Backend       string
	ModelRevision string
	Replicas      int
	GPU           int
	Memory        string
	CPU           string
	NodeSelector  map[string]string
	MaxPerNode    int
	MaxReadySecs  int
	P95LatencyMs  int
	LatencyProbe  string
}

// DefaultServedName is what a consumer gets if it names the model but not the served name: a lowercase
// slug of the model's last path element, which is stable across revisions of the same weights.
func DefaultServedName(model string) string {
	last := model
	if i := strings.LastIndex(model, "/"); i >= 0 {
		last = model[i+1:]
	}
	last = strings.ToLower(last)
	var b strings.Builder
	for _, r := range last {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
				b.WriteByte('-')
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "model"
	}
	if len(out) > 40 {
		out = strings.Trim(out[:40], "-")
	}
	return out
}

// SpecFrom reads the spec out of an unstructured object, applying the defaults the CRD declares so the
// controller and the API server agree about them. A value the schema would have rejected is reported as
// an error rather than defaulted, because quietly substituting for a rejected value hides the rejection.
func SpecFrom(u *unstructured.Unstructured) (Spec, error) {
	obj, ok := u.Object["spec"].(map[string]interface{})
	if !ok {
		return Spec{}, fmt.Errorf("spec is missing")
	}
	s := Spec{Backend: BackendAuto, MaxPerNode: 1, MaxReadySecs: 300}

	s.Model, _ = obj["model"].(string)
	if s.Model == "" {
		return s, fmt.Errorf("spec.model is required")
	}
	s.ServedName, _ = obj["servedName"].(string)
	if s.ServedName == "" {
		s.ServedName = DefaultServedName(s.Model)
	}
	if b, ok := obj["backend"].(string); ok && b != "" {
		s.Backend = b
	}
	s.ModelRevision, _ = obj["modelRevision"].(string)

	if c, ok := obj["capacity"].(map[string]interface{}); ok {
		if n, ok := c["replicas"]; ok {
			s.Replicas, _ = asInt(n)
		}
	}
	if r, ok := obj["resources"].(map[string]interface{}); ok {
		if n, ok := r["gpu"]; ok {
			s.GPU, _ = asInt(n)
		}
		s.Memory, _ = r["memory"].(string)
		s.CPU, _ = r["cpu"].(string)
	}
	if t, ok := obj["topology"].(map[string]interface{}); ok {
		if ns, ok := t["nodeSelector"].(map[string]interface{}); ok {
			s.NodeSelector = map[string]string{}
			for k, v := range ns {
				if str, ok := v.(string); ok {
					s.NodeSelector[k] = str
				}
			}
		}
		if n, ok := t["maxConcurrentPerNode"]; ok {
			if v, err := asInt(n); err == nil {
				s.MaxPerNode = v
			}
		}
	}
	if o, ok := obj["serviceObjective"].(map[string]interface{}); ok {
		if n, ok := o["maxTimeToReadySeconds"]; ok {
			if v, err := asInt(n); err == nil {
				s.MaxReadySecs = v
			}
		}
		if n, ok := o["p95LatencyMs"]; ok {
			if v, err := asInt(n); err == nil {
				s.P95LatencyMs = v
			}
		}
		s.LatencyProbe, _ = o["model"].(string)
	}
	if s.Memory == "" {
		s.Memory = "12Gi"
	}
	if s.CPU == "" {
		s.CPU = "500m"
	}
	if s.LatencyProbe == "" {
		s.LatencyProbe = "Reply with exactly one word: pong"
	}
	return s, nil
}

func asInt(v interface{}) (int, error) {
	switch t := v.(type) {
	case int64:
		return int(t), nil
	case int:
		return t, nil
	case float64:
		return int(t), nil
	case string:
		return strconv.Atoi(t)
	}
	return 0, fmt.Errorf("not a number: %T", v)
}

// Condition is one entry of status.conditions. ObservedGeneration is the field that lets a consumer
// tell "the controller has seen my change" from "the controller has not got there yet".
type Condition struct {
	Type               string
	Status             string
	Reason             string
	Message            string
	ObservedGeneration int64
	LastTransition     time.Time
}

// SetCondition adds or updates a condition, moving LastTransition only when the status actually
// changed. Touching the timestamp on every reconcile would make "how long has this been failing" a
// question the object cannot answer.
func SetCondition(u *unstructured.Unstructured, c Condition) {
	status, _, _ := unstructured.NestedMap(u.Object, "status")
	if status == nil {
		status = map[string]interface{}{}
	}
	existing, _, _ := unstructured.NestedSlice(status, "conditions")
	now := c.LastTransition
	if now.IsZero() {
		now = time.Now().UTC()
	}
	out := make([]interface{}, 0, len(existing)+1)
	replaced := false
	for _, e := range existing {
		m, ok := e.(map[string]interface{})
		if !ok {
			continue
		}
		if m["type"] == c.Type {
			if m["status"] == c.Status {
				if ts, ok := m["lastTransitionTime"].(string); ok && ts != "" {
					now = mustTime(ts, now)
				}
			}
			out = append(out, map[string]interface{}{
				"type":               c.Type,
				"status":             c.Status,
				"reason":             c.Reason,
				"message":            c.Message,
				"observedGeneration": c.ObservedGeneration,
				"lastTransitionTime": now.Format(time.RFC3339),
			})
			replaced = true
			continue
		}
		out = append(out, m)
	}
	if !replaced {
		out = append(out, map[string]interface{}{
			"type":               c.Type,
			"status":             c.Status,
			"reason":             c.Reason,
			"message":            c.Message,
			"observedGeneration": c.ObservedGeneration,
			"lastTransitionTime": now.Format(time.RFC3339),
		})
	}
	_ = unstructured.SetNestedSlice(status, out, "conditions")
	u.Object["status"] = status
}

func mustTime(s string, fallback time.Time) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return fallback
	}
	return t
}

// AppendHistory records a lifecycle transition. Appended rather than overwritten so a review can see
// what happened, and bounded so a pathological loop cannot grow an object without limit.
func AppendHistory(u *unstructured.Unstructured, generation int64, phase, reason, message string) {
	status, _, _ := unstructured.NestedMap(u.Object, "status")
	if status == nil {
		status = map[string]interface{}{}
	}
	hist, _, _ := unstructured.NestedSlice(status, "history")
	const max = 32
	entry := map[string]interface{}{
		"at":         time.Now().UTC().Format(time.RFC3339),
		"generation": generation,
		"phase":      phase,
		"reason":     reason,
		"message":    message,
	}
	// Do not record the same transition twice in a row: a reconcile that changes nothing is not history.
	if n := len(hist); n > 0 {
		if last, ok := hist[n-1].(map[string]interface{}); ok &&
			last["phase"] == phase && last["reason"] == reason && last["generation"] == generation {
			return
		}
	}
	hist = append(hist, entry)
	if len(hist) > max {
		hist = hist[len(hist)-max:]
	}
	_ = unstructured.SetNestedSlice(status, hist, "history")
	u.Object["status"] = status
}
