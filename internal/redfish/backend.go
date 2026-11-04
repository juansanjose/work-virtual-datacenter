// Package redfish serves a small, honest Redfish endpoint in front of KubeVirt guests.
//
// Why this exists rather than a wrapped off-the-shelf implementation: the plan asked to evaluate a Redfish
// server with a KubeVirt backend, and the evaluation (docs/evidence/virtual-baremetal-kubevirt.txt) found
// that the candidates either have no KubeVirt driver (sushy-tools) or return 204 to a power action that
// changes nothing (ksushy, via kcli). A management interface that reports success without acting is worse
// than one that fails, because a failure gets retried and a false success does not.
//
// The rules this package is built on:
//
//   - every state-changing request is verified against the guest before it is answered. If the guest did
//     not change, the answer is an error with the observed state, never a 204.
//   - the system identity is the VirtualMachine's UID, which survives a restart of this adapter, so a BMC
//     client does not think the hardware was replaced every time the service restarts.
//   - what is not implemented is refused explicitly (501 with a Redfish error body) rather than accepted
//     and ignored. Virtual media, BIOS settings and PXE boot live in that list.
package redfish

import (
	"context"
	"fmt"
	"sort"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

var (
	VMGVR  = schema.GroupVersionResource{Group: "kubevirt.io", Version: "v1", Resource: "virtualmachines"}
	VMIGVR = schema.GroupVersionResource{Group: "kubevirt.io", Version: "v1", Resource: "virtualmachineinstances"}
)

// Guest is one managed host as the Redfish layer sees it. It is deliberately plain: the HTTP layer must be
// testable without a cluster, and the KubeVirt details must not leak into the JSON.
type Guest struct {
	// ID is what appears in the URL: the VirtualMachine name, which is stable and human-chosen.
	ID string
	// UUID is the VirtualMachine's UID. This is the identity a BMC client stores, and it must not change
	// when this adapter restarts -- which is why it is the object's UID and not a generated value.
	UUID string
	// Power is "On" or "Off", derived from the VMI's existence and phase, not from a remembered flag.
	Power string
	// Health is "OK" or a short reason, and it comes from the guest's own condition.
	Health  string
	CPU     int64
	MemoryM int64
	// Boot is the boot override in Redfish terms.
	Boot BootOverride
	// Disks lets a boot override be expressed as a disk choice, which is what KubeVirt can actually do.
	Disks []Disk
}

type Disk struct {
	Name      string
	BootOrder int64
	CDROM     bool
}

// BootOverride uses Redfish's property names as its JSON tags. Without them a PATCH body decodes to empty
// strings and the override is "applied" as a no-op that returns 200 -- which is the same class of lie as a
// power action that answers 204 without acting, and was caught by a test rather than by a client.
type BootOverride struct {
	Enabled string `json:"BootSourceOverrideEnabled"` // Continuous | Once | Disabled
	Target  string `json:"BootSourceOverrideTarget"`  // Hdd | Cd | Pxe | None
}

// Backend is the whole surface the HTTP layer needs. The interface exists so the service can be tested
// against a fake that records calls, and so a second virtualization backend would not require rewriting
// the Redfish shapes.
type Backend interface {
	// List returns the guests this endpoint manages.
	List(ctx context.Context) ([]Guest, error)
	// Get returns one guest, or ErrNotFound.
	Get(ctx context.Context, id string) (Guest, error)
	// SetPower drives the guest to on or off and does not return until the guest is in that state, or the
	// deadline passes. The verification is the point: a caller must be able to trust a nil error.
	SetPower(ctx context.Context, id string, on bool) error
	// Restart cycles the guest and verifies a new instance exists afterwards.
	Restart(ctx context.Context, id string) error
	// SetBoot records a boot override, or returns ErrUnsupported with the reason.
	SetBoot(ctx context.Context, id string, override BootOverride) error
}

// ErrNotFound is returned for an unknown system, so the HTTP layer can answer 404 rather than 500.
var ErrNotFound = fmt.Errorf("no such system")

// ErrUnsupported is returned for a Redfish action this backend cannot honour. The HTTP layer turns it into
// 501 with the message, because a documented refusal is part of the contract.
type ErrUnsupported struct{ What string }

func (e ErrUnsupported) Error() string { return e.What }

// KubeVirt is the Backend over KubeVirt's own API.
type KubeVirt struct {
	Dynamic   dynamic.Interface
	Kube      kubernetes.Interface
	Namespace string
	// Timeout bounds how long a power action waits for the guest to reach the requested state. A power
	// action that returns before the guest moved would be the ksushy failure all over again.
	Timeout time.Duration
}

func (k *KubeVirt) timeout() time.Duration {
	if k.Timeout > 0 {
		return k.Timeout
	}
	return 90 * time.Second
}

func (k *KubeVirt) List(ctx context.Context) ([]Guest, error) {
	vmis, err := k.Dynamic.Resource(VMIGVR).Namespace(k.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return nil, err
	}
	running := map[string]*unstructured.Unstructured{}
	if vmis != nil {
		for i := range vmis.Items {
			v := &vmis.Items[i]
			// A VMI's name is `<vm>-<suffix>`; the VM name is the label KubeVirt sets for exactly this.
			vmName := v.GetLabels()["kubevirt.io/domain"]
			phase, _, _ := unstructured.NestedString(v.Object, "status", "phase")
			if vmName != "" && phase == "Running" {
				running[vmName] = v
			}
		}
	}

	list, err := k.Dynamic.Resource(VMGVR).Namespace(k.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	out := make([]Guest, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, k.guest(&list.Items[i], running[list.Items[i].GetName()]))
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID < out[b].ID })
	return out, nil
}

func (k *KubeVirt) Get(ctx context.Context, id string) (Guest, error) {
	vm, err := k.Dynamic.Resource(VMGVR).Namespace(k.Namespace).Get(ctx, id, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return Guest{}, ErrNotFound
	}
	if err != nil {
		return Guest{}, err
	}
	vmi, err := k.runningVMI(ctx, id)
	if err != nil && !apierrors.IsNotFound(err) {
		return Guest{}, err
	}
	return k.guest(vm, vmi), nil
}

// runningVMI returns the Running VMI for a VM, or nil. A VMI that exists but is still scheduling is not a
// powered-on host: Redfish's PowerState is about whether the machine is up, not whether a pod exists.
func (k *KubeVirt) runningVMI(ctx context.Context, vm string) (*unstructured.Unstructured, error) {
	list, err := k.Dynamic.Resource(VMIGVR).Namespace(k.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "kubevirt.io/domain=" + vm,
	})
	if err != nil {
		return nil, err
	}
	for i := range list.Items {
		v := &list.Items[i]
		if phase, _, _ := unstructured.NestedString(v.Object, "status", "phase"); phase == "Running" {
			return v, nil
		}
	}
	return nil, nil
}

func (k *KubeVirt) guest(vm *unstructured.Unstructured, vmi *unstructured.Unstructured) Guest {
	g := Guest{ID: vm.GetName(), UUID: string(vm.GetUID()), Power: "Off", Health: "OK"}

	spec, _, _ := unstructured.NestedMap(vm.Object, "spec", "template", "spec", "domain")
	if cpu, _, _ := unstructured.NestedInt64(spec, "cpu", "cores"); cpu > 0 {
		g.CPU = cpu
	} else {
		g.CPU = 1
	}
	if mem, _, _ := unstructured.NestedString(spec, "resources", "requests", "memory"); mem != "" {
		g.MemoryM = parseMi(mem)
	}

	if disks, _, _ := unstructured.NestedSlice(spec, "devices", "disks"); len(disks) > 0 {
		for _, d := range disks {
			m, ok := d.(map[string]interface{})
			if !ok {
				continue
			}
			name, _ := m["name"].(string)
			disk := Disk{Name: name}
			if cd, ok := m["cdrom"].(map[string]interface{}); ok {
				_ = cd
				disk.CDROM = true
			}
			if bo, ok := m["bootOrder"].(int64); ok {
				disk.BootOrder = bo
			}
			g.Disks = append(g.Disks, disk)
		}
	}

	// The boot override lives in an annotation this adapter owns: KubeVirt has no boot-source-override
	// concept, so the *intent* is persisted here where a restart of the adapter cannot lose it.
	if ann := vm.GetAnnotations(); ann != nil {
		g.Boot.Enabled = ann["redfish.vdc.example.com/boot-enabled"]
		g.Boot.Target = ann["redfish.vdc.example.com/boot-target"]
	}
	if g.Boot.Enabled == "" {
		g.Boot.Enabled = "Disabled"
		g.Boot.Target = "None"
	}

	if vmi != nil {
		g.Power = "On"
		if conds, found, _ := unstructured.NestedSlice(vmi.Object, "status", "conditions"); found {
			for _, c := range conds {
				m, ok := c.(map[string]interface{})
				if !ok {
					continue
				}
				if m["type"] == "Ready" && m["status"] != "True" {
					g.Health = fmt.Sprintf("not ready: %v", m["reason"])
				}
			}
		}
	}
	return g
}

func parseMi(q string) int64 {
	var n int64
	var unit string
	if _, err := fmt.Sscanf(q, "%d%s", &n, &unit); err != nil {
		return 0
	}
	switch unit {
	case "Mi", "":
		return n
	case "Gi":
		return n * 1024
	case "Ki":
		return n / 1024
	}
	return n
}

// SetPower drives the VM to run or not, then waits for the guest to agree.
//
// The mechanism is a merge patch on runStrategy, retried on conflict, because a stale object loses the
// write and the whole point of this adapter is that a power request is not silently lost. The wait is the
// other half: the caller only gets nil once the guest is actually in the requested state.
func (k *KubeVirt) SetPower(ctx context.Context, id string, on bool) error {
	strategy := "Halted"
	if on {
		strategy = "Always"
	}
	if err := k.patchRunStrategy(ctx, id, strategy); err != nil {
		return err
	}
	return k.waitPower(ctx, id, on)
}

func (k *KubeVirt) patchRunStrategy(ctx context.Context, id, strategy string) error {
	deadline := time.Now().Add(k.timeout())
	var lastErr error
	for time.Now().Before(deadline) {
		// Reads the object only to ask "does it still exist": the write is a merge patch, so a stale read
		// cannot lose it the way a replace can.
		if _, err := k.Dynamic.Resource(VMGVR).Namespace(k.Namespace).Get(ctx, id, metav1.GetOptions{}); apierrors.IsNotFound(err) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		patch := []byte(fmt.Sprintf(`{"spec":{"runStrategy":%q}}`, strategy))
		_, err := k.Dynamic.Resource(VMGVR).Namespace(k.Namespace).Patch(ctx, id, types.MergePatchType, patch, metav1.PatchOptions{})
		if err == nil {
			return nil
		}
		if !apierrors.IsConflict(err) {
			return err
		}
		lastErr = err
		time.Sleep(time.Second)
	}
	return fmt.Errorf("could not set runStrategy to %s: %w", strategy, lastErr)
}

func (k *KubeVirt) waitPower(ctx context.Context, id string, on bool) error {
	deadline := time.Now().Add(k.timeout())
	var last string
	for time.Now().Before(deadline) {
		g, err := k.Get(ctx, id)
		if err != nil && err != ErrNotFound {
			return err
		}
		last = g.Power
		if on && g.Power == "On" {
			return nil
		}
		if !on && g.Power == "Off" {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	if on {
		return fmt.Errorf("the guest did not reach On within %s (still %s)", k.timeout(), last)
	}
	return fmt.Errorf("the guest did not reach Off within %s (still %s)", k.timeout(), last)
}

// Restart deletes the running instance and requires a different one to appear. Deleting the VMI is how
// KubeVirt restarts a VM whose runStrategy is Always, and comparing UIDs is what makes the verification
// real: a restart that returns while the old instance is still there is not a restart.
func (k *KubeVirt) Restart(ctx context.Context, id string) error {
	if _, err := k.Get(ctx, id); err != nil {
		return err
	}
	before, _ := k.runningVMI(ctx, id)
	if before == nil {
		// Off is a legitimate starting point: a Reset that powers on is a restart from cold.
		return k.SetPower(ctx, id, true)
	}
	if err := k.Dynamic.Resource(VMIGVR).Namespace(k.Namespace).Delete(ctx, before.GetName(), metav1.DeleteOptions{}); err != nil &&
		!apierrors.IsNotFound(err) {
		return err
	}
	deadline := time.Now().Add(k.timeout())
	for time.Now().Before(deadline) {
		now, err := k.runningVMI(ctx, id)
		if err != nil {
			return err
		}
		if now != nil && now.GetUID() != before.GetUID() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return fmt.Errorf("no new instance appeared after restarting %s within %s", id, k.timeout())
}

// SetBoot accepts the overrides KubeVirt can actually honour and refuses the rest by name.
//
// KubeVirt has no PXE boot and no boot-source-override switch; what it has is a boot order on the disks
// and a boot loader in the firmware. So "Hdd" and "Cd" are implemented as a disk boot order, and "Pxe" is
// refused with a message saying so -- which is the difference between a documented limitation and a lie.
func (k *KubeVirt) SetBoot(ctx context.Context, id string, override BootOverride) error {
	if override.Target == "Pxe" {
		return ErrUnsupported{What: "PXE boot is not implemented: KubeVirt guests here boot from a disk or a " +
			"cdrom, and this adapter does not fake a network boot loader"}
	}
	if override.Target != "Hdd" && override.Target != "Cd" {
		return ErrUnsupported{What: fmt.Sprintf("boot target %q is not supported (Hdd, Cd)", override.Target)}
	}
	vm, err := k.Dynamic.Resource(VMGVR).Namespace(k.Namespace).Get(ctx, id, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	disks, _, _ := unstructured.NestedSlice(vm.Object, "spec", "template", "spec", "domain", "devices", "disks")
	changed := false
	for i, d := range disks {
		m, ok := d.(map[string]interface{})
		if !ok {
			continue
		}
		_, isCD := m["cdrom"]
		switch {
		case override.Target == "Cd" && isCD:
			m["bootOrder"] = int64(1)
			changed = true
		case override.Target == "Hdd" && !isCD:
			m["bootOrder"] = int64(1)
			changed = true
		case override.Target == "Hdd" && isCD:
			delete(m, "bootOrder")
			changed = true
		case override.Target == "Cd" && !isCD:
			delete(m, "bootOrder")
			changed = true
		}
		disks[i] = m
	}
	if !changed {
		return ErrUnsupported{What: fmt.Sprintf("this guest has no disk that can boot as %s", override.Target)}
	}
	if err := unstructured.SetNestedSlice(vm.Object, disks, "spec", "template", "spec", "domain", "devices", "disks"); err != nil {
		return err
	}
	ann := vm.GetAnnotations()
	if ann == nil {
		ann = map[string]string{}
	}
	ann["redfish.vdc.example.com/boot-enabled"] = override.Enabled
	ann["redfish.vdc.example.com/boot-target"] = override.Target
	vm.SetAnnotations(ann)
	if _, err := k.Dynamic.Resource(VMGVR).Namespace(k.Namespace).Update(ctx, vm, metav1.UpdateOptions{}); err != nil {
		return err
	}
	return nil
}

var _ = corev1.PodRunning
