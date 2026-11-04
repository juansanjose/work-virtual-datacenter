package redfish

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
)

// Service is the HTTP surface. It is small on purpose: the Redfish resources a BMC client actually uses to
// manage a host are the service root, the Systems collection, the system itself, its reset action and its
// boot override. Everything else this adapter does not implement is answered with a documented 501 rather
// than a plausible-looking JSON document, because a fake resource is indistinguishable from a working one
// until someone depends on it.
type Service struct {
	Backend Backend
	User    string
	Pass    string
	Logf    func(format string, args ...interface{})
}

func (s *Service) logf(format string, args ...interface{}) {
	if s.Logf != nil {
		s.Logf(format, args...)
		return
	}
	log.Printf(format, args...)
}

// Handler wires the routes.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/redfish/v1", s.auth(s.root))
	mux.HandleFunc("/redfish/v1/", s.auth(s.route))
	return mux
}

// auth is basic authentication, and it is required rather than optional: every Redfish BMC in the world
// authenticates, and an adapter that silently allows anonymous power control is a security bug with a
// friendly name.
func (s *Service) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || s.User == "" || subtle.ConstantTimeCompare([]byte(u), []byte(s.User)) != 1 ||
			subtle.ConstantTimeCompare([]byte(p), []byte(s.Pass)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="redfish"`)
			writeError(w, http.StatusUnauthorized, "Base.1.0.NoValidSession", "credentials are required")
			return
		}
		next(w, r)
	}
}

func (s *Service) root(w http.ResponseWriter, r *http.Request) {
	if p := strings.TrimSuffix(r.URL.Path, "/"); p != "/redfish/v1" {
		writeError(w, http.StatusNotFound, "Base.1.0.ResourceMissingAtURI", "no such resource")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"@odata.type":    "#ServiceRoot.v1_5_0.ServiceRoot",
		"@odata.id":      "/redfish/v1",
		"Id":             "RootService",
		"Name":           "KubeVirt Redfish Service",
		"RedfishVersion": "1.5.0",
		"UUID":           "vdc-kubevirt-redfish",
		"Systems":        map[string]string{"@odata.id": "/redfish/v1/Systems"},
		"Managers":       map[string]string{"@odata.id": "/redfish/v1/Managers"},
		"SessionService": map[string]string{"@odata.id": "/redfish/v1/SessionService"},
		"Links":          map[string]interface{}{"Sessions": map[string]string{"@odata.id": "/redfish/v1/SessionService/Sessions"}},
	})
}

func (s *Service) route(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/redfish/v1/")
	parts := strings.Split(strings.Trim(path, "/"), "/")

	switch {
	case len(parts) == 1 && parts[0] == "Systems" && r.Method == http.MethodGet:
		s.systems(w, r)
	case len(parts) == 2 && parts[0] == "Systems" && r.Method == http.MethodGet:
		s.system(w, r, parts[1])
	case len(parts) == 2 && parts[0] == "Systems" && r.Method == http.MethodPatch:
		s.patchSystem(w, r, parts[1])
	case len(parts) == 4 && parts[0] == "Systems" && parts[2] == "Actions" &&
		parts[3] == "ComputerSystem.Reset" && r.Method == http.MethodPost:
		s.reset(w, r, parts[1])
	case len(parts) == 2 && parts[0] == "Managers" && r.Method == http.MethodGet:
		s.manager(w, r, parts[1])
	default:
		writeError(w, http.StatusNotImplemented, "Base.1.0.ActionNotSupported",
			fmt.Sprintf("%s %s is not implemented by this adapter", r.Method, r.URL.Path))
	}
}

func (s *Service) systems(w http.ResponseWriter, r *http.Request) {
	guests, err := s.Backend.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Base.1.0.InternalError", err.Error())
		return
	}
	members := make([]map[string]string, 0, len(guests))
	for _, g := range guests {
		members = append(members, map[string]string{"@odata.id": "/redfish/v1/Systems/" + g.ID})
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"@odata.type":         "#ComputerSystemCollection.ComputerSystemCollection",
		"@odata.id":           "/redfish/v1/Systems",
		"Name":                "Computer System Collection",
		"Members@odata.count": len(members),
		"Members":             members,
	})
}

func (s *Service) system(w http.ResponseWriter, r *http.Request, id string) {
	g, err := s.Backend.Get(r.Context(), id)
	if err == ErrNotFound {
		writeError(w, http.StatusNotFound, "Base.1.0.ResourceMissingAtURI", "no such system: "+id)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Base.1.0.InternalError", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, systemDoc(g))
}

func systemDoc(g Guest) map[string]interface{} {
	disks := make([]map[string]interface{}, 0, len(g.Disks))
	for _, d := range g.Disks {
		disks = append(disks, map[string]interface{}{"Name": d.Name, "BootOrder": d.BootOrder, "CDROM": d.CDROM})
	}
	return map[string]interface{}{
		"@odata.type": "#ComputerSystem.v1_5_0.ComputerSystem",
		"@odata.id":   "/redfish/v1/Systems/" + g.ID,
		"Id":          g.ID,
		"Name":        g.ID,
		// The UUID is the KubeVirt object UID: stable across restarts of this adapter, which is what a BMC
		// client keys on. A generated value here would look like new hardware on every deploy.
		"UUID":             g.UUID,
		"SystemType":       "Virtual",
		"PowerState":       g.Power,
		"Status":           map[string]string{"State": "Enabled", "Health": healthWord(g.Health)},
		"ProcessorSummary": map[string]interface{}{"Count": g.CPU, "Model": "KubeVirt vCPU"},
		"MemorySummary":    map[string]interface{}{"TotalSystemMemoryGiB": float64(g.MemoryM) / 1024.0},
		"Boot": map[string]interface{}{
			"BootSourceOverrideEnabled":                        g.Boot.Enabled,
			"BootSourceOverrideTarget":                         g.Boot.Target,
			"BootSourceOverrideTarget@Redfish.AllowableValues": []string{"Hdd", "Cd", "Pxe", "None"},
		},
		"Storage": map[string]interface{}{"Disks": disks},
		"Actions": map[string]interface{}{
			"#ComputerSystem.Reset": map[string]interface{}{
				"target":                            "/redfish/v1/Systems/" + g.ID + "/Actions/ComputerSystem.Reset",
				"ResetType@Redfish.AllowableValues": []string{"On", "ForceOff", "GracefulShutdown", "ForceRestart", "PowerCycle"},
			},
		},
	}
}

func healthWord(s string) string {
	if s == "" || s == "OK" {
		return "OK"
	}
	return "Warning"
}

func (s *Service) reset(w http.ResponseWriter, r *http.Request, id string) {
	var body struct {
		ResetType string `json:"ResetType"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Base.1.0.MalformedJSON", err.Error())
		return
	}
	ctx := r.Context()
	switch body.ResetType {
	case "On":
		if err := s.Backend.SetPower(ctx, id, true); err != nil {
			s.failPower(w, id, err)
			return
		}
	case "ForceOff", "GracefulShutdown":
		if err := s.Backend.SetPower(ctx, id, false); err != nil {
			s.failPower(w, id, err)
			return
		}
	case "ForceRestart", "PowerCycle":
		if err := s.Backend.Restart(ctx, id); err != nil {
			s.failPower(w, id, err)
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "Base.1.0.ActionParameterNotSupported",
			fmt.Sprintf("ResetType %q is not supported (On, ForceOff, GracefulShutdown, ForceRestart, PowerCycle)", body.ResetType))
		return
	}
	// The backend has already waited for the guest to change, so reaching here means the state is real. The
	// body carries the resulting state so a client does not have to poll to learn what happened.
	g, _ := s.Backend.Get(ctx, id)
	s.logf("reset %s %s -> PowerState %s", id, body.ResetType, g.Power)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"@odata.type": "#ComputerSystem.v1_5_0.ComputerSystem",
		"Id":          g.ID,
		"PowerState":  g.Power,
		"Status":      map[string]string{"Health": healthWord(g.Health)},
	})
}

func (s *Service) failPower(w http.ResponseWriter, id string, err error) {
	if err == ErrNotFound {
		writeError(w, http.StatusNotFound, "Base.1.0.ResourceMissingAtURI", "no such system: "+id)
		return
	}
	if unsup, ok := err.(ErrUnsupported); ok {
		writeError(w, http.StatusNotImplemented, "Base.1.0.ActionNotSupported", unsup.What)
		return
	}
	// A power action that did not take effect is a server-side failure with the reason, never a 204.
	s.logf("power action on %s failed: %v", id, err)
	writeError(w, http.StatusInternalServerError, "Base.1.0.InternalError", err.Error())
}

func (s *Service) patchSystem(w http.ResponseWriter, r *http.Request, id string) {
	var body struct {
		Boot *BootOverride `json:"Boot"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Base.1.0.MalformedJSON", err.Error())
		return
	}
	if body.Boot == nil {
		writeError(w, http.StatusBadRequest, "Base.1.0.PropertyUnknownOrNotInPayload",
			"this adapter supports patching Boot only")
		return
	}
	if err := s.Backend.SetBoot(r.Context(), id, *body.Boot); err != nil {
		s.failPower(w, id, err)
		return
	}
	g, _ := s.Backend.Get(r.Context(), id)
	s.logf("boot override %s -> %s/%s", id, g.Boot.Enabled, g.Boot.Target)
	writeJSON(w, http.StatusOK, systemDoc(g))
}

// manager exists because clients read it before they trust a system, and refusing it would make the
// endpoint look broken rather than small.
func (s *Service) manager(w http.ResponseWriter, r *http.Request, id string) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"@odata.type": "#Manager.v1_5_0.Manager",
		"@odata.id":   "/redfish/v1/Managers/" + id,
		"Id":          id,
		"Name":        "KubeVirt BMC shim",
		"ManagerType": "BMC",
		"Status":      map[string]string{"State": "Enabled", "Health": "OK"},
		"Actions":     map[string]interface{}{},
	})
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError uses the Redfish error envelope, so a client's error handling works instead of receiving a
// bare status code with no message.
func writeError(w http.ResponseWriter, code int, messageID, message string) {
	writeJSON(w, code, map[string]interface{}{
		"error": map[string]interface{}{
			"code":    messageID,
			"message": message,
			"@Message.ExtendedInfo": []map[string]string{
				{"MessageId": messageID, "Message": message},
			},
		},
	})
}

var _ = context.Background
