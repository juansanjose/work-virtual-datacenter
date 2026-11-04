package redfish

import (
	"context"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func vm(name, uid, strategy string, disks []interface{}) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "kubevirt.io/v1", "kind": "VirtualMachine",
		"metadata": map[string]interface{}{"name": name, "namespace": "virtual-baremetal", "uid": uid},
		"spec": map[string]interface{}{
			"runStrategy": strategy,
			"template": map[string]interface{}{"spec": map[string]interface{}{
				"domain": map[string]interface{}{
					"cpu":       map[string]interface{}{"cores": int64(1)},
					"resources": map[string]interface{}{"requests": map[string]interface{}{"memory": "512Mi"}},
					"devices":   map[string]interface{}{"disks": disks},
				},
			}},
		},
	}}
}

func vmi(vmName, uid string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "kubevirt.io/v1", "kind": "VirtualMachineInstance",
		"metadata": map[string]interface{}{
			"name": vmName + "-abc12", "namespace": "virtual-baremetal", "uid": uid,
			"labels": map[string]interface{}{"kubevirt.io/domain": vmName},
		},
		"status": map[string]interface{}{"phase": "Running", "conditions": []interface{}{
			map[string]interface{}{"type": "Ready", "status": "True"},
		}},
	}}
}

func newKV(objs ...runtime.Object) *KubeVirt {
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			VMGVR:  "VirtualMachineList",
			VMIGVR: "VirtualMachineInstanceList",
		}, objs...)
	return &KubeVirt{Dynamic: dyn, Namespace: "virtual-baremetal", Timeout: 300 * time.Millisecond}
}

// Power is derived from a Running VMI, not from a remembered flag: a VM whose pod is still scheduling is
// not a powered-on host.
func TestListAndGetDerivePowerFromTheRunningInstance(t *testing.T) {
	disks := []interface{}{map[string]interface{}{"name": "boot", "disk": map[string]interface{}{"bus": "virtio"}}}
	kv := newKV(
		vm("bm-01", "uid-on", "Always", disks),
		vm("bm-02", "uid-off", "Manual", disks),
		vmi("bm-01", "vmi-uid-1"),
	)
	guests, err := kv.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(guests) != 2 {
		t.Fatalf("guests = %d, want 2", len(guests))
	}
	states := map[string]string{}
	for _, g := range guests {
		states[g.ID] = g.Power
	}
	if states["bm-01"] != "On" || states["bm-02"] != "Off" {
		t.Errorf("power states = %v, want bm-01 On and bm-02 Off", states)
	}
	if guests[0].UUID != "uid-on" {
		t.Errorf("UUID = %q, want the VirtualMachine UID", guests[0].UUID)
	}
	if guests[0].CPU != 1 || guests[0].MemoryM != 512 {
		t.Errorf("cpu/memory = %d/%d, want 1/512", guests[0].CPU, guests[0].MemoryM)
	}
}

func TestGetUnknownIsNotFound(t *testing.T) {
	kv := newKV()
	if _, err := kv.Get(context.Background(), "nope"); err != ErrNotFound {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// SetPower must not report success unless the guest reached the requested state. The fake never creates a
// VMI, so the honest outcome is an error that names the state it observed -- and the string matters,
// because that is what the operator reads at 3am.
func TestSetPowerFailsWhenTheGuestDoesNotChange(t *testing.T) {
	disks := []interface{}{map[string]interface{}{"name": "boot"}}
	kv := newKV(vm("bm-02", "uid-off", "Manual", disks))
	err := kv.SetPower(context.Background(), "bm-02", true)
	if err == nil {
		t.Fatal("SetPower returned nil although no instance ever appeared")
	}
	if !strings.Contains(err.Error(), "did not reach On") {
		t.Errorf("error should name the state it observed, got %v", err)
	}
}

func TestSetPowerOnAGuestThatIsAlreadyOnIsStillVerified(t *testing.T) {
	disks := []interface{}{map[string]interface{}{"name": "boot"}}
	kv := newKV(vm("bm-01", "uid-on", "Always", disks), vmi("bm-01", "vmi-1"))
	if err := kv.SetPower(context.Background(), "bm-01", true); err != nil {
		t.Errorf("starting an already-running guest should succeed, got %v", err)
	}
}

// PXE is refused by name: this backend cannot fake a network boot loader, and pretending would make the
// resource look implemented.
func TestBootPxeIsUnsupportedWithAReason(t *testing.T) {
	disks := []interface{}{map[string]interface{}{"name": "boot"}}
	kv := newKV(vm("bm-01", "uid", "Manual", disks))
	err := kv.SetBoot(context.Background(), "bm-01", BootOverride{Enabled: "Once", Target: "Pxe"})
	unsup, ok := err.(ErrUnsupported)
	if !ok {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
	if !strings.Contains(unsup.What, "PXE") {
		t.Errorf("the refusal should name PXE: %q", unsup.What)
	}
}

// Boot selection is implemented as the disk boot order, which is what KubeVirt actually has, and the
// override is recorded on the object so a restart of the adapter does not lose the intent.
func TestBootHddSetsDiskOrderAndRecordsTheOverride(t *testing.T) {
	disks := []interface{}{
		map[string]interface{}{"name": "boot"},
		map[string]interface{}{"name": "cd", "cdrom": map[string]interface{}{"bus": "sata"}},
	}
	kv := newKV(vm("bm-01", "uid", "Manual", disks))
	if err := kv.SetBoot(context.Background(), "bm-01", BootOverride{Enabled: "Once", Target: "Cd"}); err != nil {
		t.Fatalf("SetBoot Cd: %v", err)
	}
	g, err := kv.Get(context.Background(), "bm-01")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if g.Boot.Target != "Cd" || g.Boot.Enabled != "Once" {
		t.Errorf("override not recorded: %+v", g.Boot)
	}
	var cdOrder, bootOrder int64
	for _, d := range g.Disks {
		if d.CDROM {
			cdOrder = d.BootOrder
		} else {
			bootOrder = d.BootOrder
		}
	}
	if cdOrder != 1 || bootOrder != 0 {
		t.Errorf("boot order cd=%d hdd=%d, want the cdrom first (1) and the disk not first (0)", cdOrder, bootOrder)
	}
}

// A restart has to be a new instance, not the old one still running.
func TestRestartRequiresANewInstance(t *testing.T) {
	disks := []interface{}{map[string]interface{}{"name": "boot"}}
	kv := newKV(vm("bm-01", "uid-on", "Always", disks), vmi("bm-01", "vmi-old"))
	err := kv.Restart(context.Background(), "bm-01")
	if err == nil {
		t.Fatal("restart reported success although no new instance appeared")
	}
	if !strings.Contains(err.Error(), "no new instance") {
		t.Errorf("error should say no new instance appeared, got %v", err)
	}
}

var _ = metav1.Now
