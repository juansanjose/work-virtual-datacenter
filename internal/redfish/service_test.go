package redfish

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeBackend records what the HTTP layer asked for and can be told to fail. The point of the tests below is
// the contract between HTTP and backend, not KubeVirt: a 204 that hides a failure is the bug this package
// exists to avoid, so the tests assert on that directly.
type fakeBackend struct {
	guests   map[string]Guest
	powerErr error
	bootErr  error
	calls    []string
}

func (f *fakeBackend) List(context.Context) ([]Guest, error) {
	out := make([]Guest, 0, len(f.guests))
	for _, g := range f.guests {
		out = append(out, g)
	}
	return out, nil
}

func (f *fakeBackend) Get(_ context.Context, id string) (Guest, error) {
	g, ok := f.guests[id]
	if !ok {
		return Guest{}, ErrNotFound
	}
	return g, nil
}

func (f *fakeBackend) SetPower(_ context.Context, id string, on bool) error {
	f.calls = append(f.calls, fmt.Sprintf("power:%s:%v", id, on))
	if f.powerErr != nil {
		return f.powerErr
	}
	g, ok := f.guests[id]
	if !ok {
		return ErrNotFound
	}
	if on {
		g.Power = "On"
	} else {
		g.Power = "Off"
	}
	f.guests[id] = g
	return nil
}

func (f *fakeBackend) Restart(_ context.Context, id string) error {
	f.calls = append(f.calls, "restart:"+id)
	return f.powerErr
}

func (f *fakeBackend) SetBoot(_ context.Context, id string, o BootOverride) error {
	f.calls = append(f.calls, fmt.Sprintf("boot:%s:%s", id, o.Target))
	if f.bootErr != nil {
		return f.bootErr
	}
	g, ok := f.guests[id]
	if !ok {
		return ErrNotFound
	}
	g.Boot = o
	f.guests[id] = g
	return nil
}

func newService() (*Service, *fakeBackend) {
	b := &fakeBackend{guests: map[string]Guest{
		"bm-01": {ID: "bm-01", UUID: "uid-1234-5678", Power: "Off", Health: "OK", CPU: 1, MemoryM: 512,
			Boot:  BootOverride{Enabled: "Disabled", Target: "None"},
			Disks: []Disk{{Name: "boot", BootOrder: 0}}},
	}}
	return &Service{Backend: b, User: "admin", Pass: "s3cret", Logf: func(string, ...interface{}) {}}, b
}

func do(t *testing.T, h http.Handler, method, path, user, pass, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	if user != "" {
		r.SetBasicAuth(user, pass)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// Authentication is required, not optional. An anonymous power control endpoint is a security bug.
func TestAuthIsRequired(t *testing.T) {
	svc, _ := newService()
	h := svc.Handler()

	if w := do(t, h, "GET", "/redfish/v1/Systems", "", "", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("no credentials: %d, want 401", w.Code)
	}
	if w := do(t, h, "GET", "/redfish/v1/Systems", "admin", "wrong", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("wrong password: %d, want 401", w.Code)
	}
	if w := do(t, h, "GET", "/redfish/v1/Systems", "admin", "s3cret", ""); w.Code != http.StatusOK {
		t.Errorf("valid credentials: %d, want 200", w.Code)
	}
}

func TestRootAndCollection(t *testing.T) {
	svc, _ := newService()
	h := svc.Handler()

	w := do(t, h, "GET", "/redfish/v1", "admin", "s3cret", "")
	if w.Code != http.StatusOK {
		t.Fatalf("root: %d", w.Code)
	}
	var root map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &root)
	if root["RedfishVersion"] == nil || root["Systems"] == nil {
		t.Errorf("root is missing RedfishVersion or Systems: %v", root)
	}

	w = do(t, h, "GET", "/redfish/v1/Systems", "admin", "s3cret", "")
	var coll map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &coll)
	if coll["Members@odata.count"].(float64) != 1 {
		t.Errorf("collection count = %v, want 1", coll["Members@odata.count"])
	}
}

// The UUID is what a BMC client keys on. If it were generated per request, every read would look like new
// hardware, and that is the failure the adapter must not have.
func TestSystemIdentityIsStable(t *testing.T) {
	svc, _ := newService()
	h := svc.Handler()
	var first, second map[string]interface{}
	_ = json.Unmarshal(do(t, h, "GET", "/redfish/v1/Systems/bm-01", "admin", "s3cret", "").Body.Bytes(), &first)
	_ = json.Unmarshal(do(t, h, "GET", "/redfish/v1/Systems/bm-01", "admin", "s3cret", "").Body.Bytes(), &second)
	if first["UUID"] != second["UUID"] || first["UUID"] == "" {
		t.Errorf("UUID changed between reads: %v then %v", first["UUID"], second["UUID"])
	}
	if first["PowerState"] != "Off" {
		t.Errorf("PowerState = %v, want Off", first["PowerState"])
	}
}

// A power action answers with the state it produced, so a client does not have to poll to find out whether
// anything happened.
func TestResetOnReportsTheResultingState(t *testing.T) {
	svc, b := newService()
	h := svc.Handler()

	w := do(t, h, "POST", "/redfish/v1/Systems/bm-01/Actions/ComputerSystem.Reset", "admin", "s3cret",
		`{"ResetType":"On"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("reset On: %d %s", w.Code, w.Body.String())
	}
	var body map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body["PowerState"] != "On" {
		t.Errorf("PowerState in response = %v, want On", body["PowerState"])
	}
	if len(b.calls) != 1 || b.calls[0] != "power:bm-01:true" {
		t.Errorf("backend calls = %v", b.calls)
	}
}

// This is the whole reason the package exists: a power action that failed must not look like one that
// worked. The old adapter answered 204 here.
func TestFailedPowerActionIsNeverASuccess(t *testing.T) {
	svc, b := newService()
	b.powerErr = errors.New("the guest did not reach On within 90s (still Off)")
	h := svc.Handler()

	w := do(t, h, "POST", "/redfish/v1/Systems/bm-01/Actions/ComputerSystem.Reset", "admin", "s3cret",
		`{"ResetType":"On"}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("failed power action returned %d, want 500", w.Code)
	}
	if !strings.Contains(w.Body.String(), "did not reach On") {
		t.Errorf("the error does not say what happened: %s", w.Body.String())
	}
}

func TestUnsupportedResetTypeIsRefused(t *testing.T) {
	svc, _ := newService()
	w := do(t, svc.Handler(), "POST", "/redfish/v1/Systems/bm-01/Actions/ComputerSystem.Reset",
		"admin", "s3cret", `{"ResetType":"Nmi"}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("Nmi reset: %d, want 400", w.Code)
	}
}

// An action this adapter cannot honour is refused by name, not accepted and ignored.
func TestUnsupportedBootTargetIsRefusedWithReason(t *testing.T) {
	svc, b := newService()
	b.bootErr = ErrUnsupported{What: "PXE boot is not implemented: KubeVirt guests here boot from a disk or a cdrom"}
	w := do(t, svc.Handler(), "PATCH", "/redfish/v1/Systems/bm-01", "admin", "s3cret",
		`{"Boot":{"BootSourceOverrideEnabled":"Once","BootSourceOverrideTarget":"Pxe"}}`)
	if w.Code != http.StatusNotImplemented {
		t.Fatalf("PXE override: %d, want 501", w.Code)
	}
	if !strings.Contains(w.Body.String(), "PXE boot is not implemented") {
		t.Errorf("the refusal does not explain itself: %s", w.Body.String())
	}
}

func TestBootOverrideIsAppliedAndReported(t *testing.T) {
	svc, _ := newService()
	w := do(t, svc.Handler(), "PATCH", "/redfish/v1/Systems/bm-01", "admin", "s3cret",
		`{"Boot":{"BootSourceOverrideEnabled":"Once","BootSourceOverrideTarget":"Hdd"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("boot override: %d %s", w.Code, w.Body.String())
	}
	var body map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	boot := body["Boot"].(map[string]interface{})
	if boot["BootSourceOverrideTarget"] != "Hdd" || boot["BootSourceOverrideEnabled"] != "Once" {
		t.Errorf("boot override not reflected: %v", boot)
	}
}

func TestUnknownSystemAndRoute(t *testing.T) {
	svc, _ := newService()
	h := svc.Handler()
	if w := do(t, h, "GET", "/redfish/v1/Systems/nope", "admin", "s3cret", ""); w.Code != http.StatusNotFound {
		t.Errorf("unknown system: %d, want 404", w.Code)
	}
	// Virtual media and BIOS are not implemented, and saying so is part of the contract.
	if w := do(t, h, "GET", "/redfish/v1/Systems/bm-01/BIOS", "admin", "s3cret", ""); w.Code != http.StatusNotImplemented {
		t.Errorf("unimplemented resource: %d, want 501", w.Code)
	}
	if w := do(t, h, "POST", "/redfish/v1/Managers/bm-01/VirtualMedia/Cd/Actions/VirtualMedia.InsertMedia",
		"admin", "s3cret", `{}`); w.Code != http.StatusNotImplemented {
		t.Errorf("virtual media: %d, want 501", w.Code)
	}
}

func TestManagerResourceExists(t *testing.T) {
	svc, _ := newService()
	w := do(t, svc.Handler(), "GET", "/redfish/v1/Managers/bm-01", "admin", "s3cret", "")
	if w.Code != http.StatusOK {
		t.Fatalf("manager: %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"ManagerType":"BMC"`) {
		t.Errorf("manager is not a BMC: %s", w.Body.String())
	}
}
