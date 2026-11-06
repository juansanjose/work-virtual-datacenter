package agents

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/juansanjose/virtual-datacenter/internal/agentview"
)

type statusBody struct {
	ObservedAt   time.Time         `json:"observed_at"`
	Sources      map[string]string `json:"sources"`
	Agents       []Agent           `json:"agents"`
	Tasks        []json.RawMessage `json:"tasks"`
	PRs          []json.RawMessage `json:"prs"`
	Observations []json.RawMessage `json:"observations"`
	Budget       Budget            `json:"budget"`
	Paused       bool              `json:"paused"`
	Summary      agentview.Summary `json:"summary"`
}

func statusAPI(t *testing.T) *API {
	t.Helper()
	now := time.Date(2026, 11, 6, 18, 30, 0, 0, time.UTC)
	return &API{
		Store:      testStore(t),
		Now:        func() time.Time { return now },
		Principals: []Principal{{Name: "console", Token: "console-secret", Role: "coordinator"}},
	}
}

func getStatus(t *testing.T, api *API) (statusBody, []byte) {
	t.Helper()
	r := httptest.NewRequest("GET", "/v1/status", nil)
	r.Header.Set("Authorization", "Bearer console-secret")
	w := httptest.NewRecorder()
	api.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status returned %d: %s", w.Code, w.Body)
	}
	var body statusBody
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode status: %v: %s", err, w.Body)
	}
	return body, w.Body.Bytes()
}

func registerAgent(t *testing.T, api *API, agent Agent) {
	t.Helper()
	if err := api.Store.Put("register-"+agent.ID, "agents", agent.ID, "scheduler", agent); err != nil {
		t.Fatal(err)
	}
}

// checkSummaryMatchesRows asserts the summary agrees with the agent rows in the
// same response, which is the exactness property the API documents.
func checkSummaryMatchesRows(t *testing.T, body statusBody) {
	t.Helper()
	want := agentview.Summarize(rowsOf(body.Agents))
	if body.Summary.TotalAgents != want.TotalAgents || body.Summary.ActiveAgents != want.ActiveAgents || body.Summary.StaleAgents != want.StaleAgents {
		t.Fatalf("summary %+v does not match rows %+v", body.Summary, want)
	}
	if len(body.Summary.ByTeam) != len(want.ByTeam) {
		t.Fatalf("summary by_team %v does not match rows %v", body.Summary.ByTeam, want.ByTeam)
	}
	for team, n := range want.ByTeam {
		if body.Summary.ByTeam[team] != n {
			t.Fatalf("summary by_team[%s]=%d want %d (%v)", team, body.Summary.ByTeam[team], n, body.Summary.ByTeam)
		}
	}
	if body.Summary.StaleAgents != countStaleRows(body.Agents) {
		t.Fatalf("summary stale=%d but rows report %d stale", body.Summary.StaleAgents, countStaleRows(body.Agents))
	}
}

func rowsOf(agents []Agent) []map[string]any {
	rows := make([]map[string]any, 0, len(agents))
	for _, a := range agents {
		rows = append(rows, map[string]any{"team": a.Team, "status": a.Status, "stale": a.Stale})
	}
	return rows
}

func countStaleRows(agents []Agent) int {
	n := 0
	for _, a := range agents {
		if a.Stale {
			n++
		}
	}
	return n
}

func TestStatusSummaryEmptyFleet(t *testing.T) {
	api := statusAPI(t)
	body, raw := getStatus(t, api)
	if body.Summary.TotalAgents != 0 || body.Summary.ActiveAgents != 0 || body.Summary.StaleAgents != 0 {
		t.Fatalf("empty fleet summary not zero: %s", raw)
	}
	if body.Summary.ByTeam == nil || len(body.Summary.ByTeam) != 0 {
		t.Fatalf("empty fleet by_team must be an empty object: %s", raw)
	}
	// Existing status fields are unchanged by the summary addition.
	if body.ObservedAt.IsZero() || body.Sources["registry"] != "sqlite" || body.Agents == nil || body.Tasks == nil {
		t.Fatalf("existing status fields missing: %s", raw)
	}
}

func TestStatusSummaryCountsChildrenOnce(t *testing.T) {
	api := statusAPI(t)
	now := api.now()
	registerAgent(t, api, Agent{ID: "parent", Team: "go", Runtime: "hermes", Model: "deepseek", Status: "running", Heartbeat: now})
	registerAgent(t, api, Agent{ID: "child", ParentID: "parent", Team: "go", Runtime: "hermes", Model: "deepseek", Status: "working", Heartbeat: now})
	registerAgent(t, api, Agent{ID: "grandchild", ParentID: "child", Team: "kubernetes", Runtime: "codex", Model: "gpt", Status: "idle", Heartbeat: now})

	body, raw := getStatus(t, api)
	if body.Summary.TotalAgents != 3 {
		t.Fatalf("total_agents=%d want 3 (each registry record once): %s", body.Summary.TotalAgents, raw)
	}
	if body.Summary.ByTeam["go"] != 2 || body.Summary.ByTeam["kubernetes"] != 1 || len(body.Summary.ByTeam) != 2 {
		t.Fatalf("by_team=%v want go:2 kubernetes:1: %s", body.Summary.ByTeam, raw)
	}
	if body.Summary.ActiveAgents != 3 {
		t.Fatalf("active_agents=%d want 3: %s", body.Summary.ActiveAgents, raw)
	}
	checkSummaryMatchesRows(t, body)
}

func TestStatusSummaryActiveStatuses(t *testing.T) {
	api := statusAPI(t)
	now := api.now()
	agents := []Agent{
		{ID: "dispatching", Team: "go", Runtime: "hermes", Model: "m", Status: "dispatching", Heartbeat: now},
		{ID: "running", Team: "go", Runtime: "hermes", Model: "m", Status: "running", Heartbeat: now},
		{ID: "working", Team: "go", Runtime: "codex", Model: "m", Status: "working", Heartbeat: now},
		{ID: "idle", Team: "monitoring", Runtime: "codex", Model: "m", Status: "idle", Heartbeat: now},
		{ID: "registered", Team: "compute", Runtime: "codex", Model: "m", Status: "registered", Heartbeat: now},
		{ID: "blocked", Team: "compute", Runtime: "codex", Model: "m", Status: "blocked", Heartbeat: now},
		{ID: "completed", Team: "compute", Runtime: "codex", Model: "m", Status: "completed", Heartbeat: now},
		{ID: "failed", Team: "slurm", Runtime: "codex", Model: "m", Status: "failed", Heartbeat: now},
	}
	for _, agent := range agents {
		registerAgent(t, api, agent)
	}
	body, raw := getStatus(t, api)
	if body.Summary.TotalAgents != len(agents) {
		t.Fatalf("total_agents=%d want %d: %s", body.Summary.TotalAgents, len(agents), raw)
	}
	if body.Summary.ActiveAgents != 4 {
		t.Fatalf("active_agents=%d want 4: %s", body.Summary.ActiveAgents, raw)
	}
	checkSummaryMatchesRows(t, body)
}

func TestStatusSummaryStaleAgents(t *testing.T) {
	api := statusAPI(t)
	now := api.now()
	registerAgent(t, api, Agent{ID: "live", Team: "go", Runtime: "hermes", Model: "m", Status: "running", Heartbeat: now})
	registerAgent(t, api, Agent{ID: "quiet", Team: "go", Runtime: "hermes", Model: "m", Status: "running", Heartbeat: now.Add(-2 * time.Minute)})
	// Staleness only applies to running/working/idle rows in the API projection.
	registerAgent(t, api, Agent{ID: "finished", Team: "go", Runtime: "hermes", Model: "m", Status: "completed", Heartbeat: now.Add(-2 * time.Minute)})

	body, raw := getStatus(t, api)
	if body.Summary.TotalAgents != 3 {
		t.Fatalf("total_agents=%d want 3: %s", body.Summary.TotalAgents, raw)
	}
	if body.Summary.StaleAgents != 1 {
		t.Fatalf("stale_agents=%d want 1: %s", body.Summary.StaleAgents, raw)
	}
	for _, agent := range body.Agents {
		if agent.ID == "quiet" && !agent.Stale {
			t.Fatalf("row quiet not marked stale: %s", raw)
		}
		if agent.ID != "quiet" && agent.Stale {
			t.Fatalf("row %s unexpectedly stale: %s", agent.ID, raw)
		}
	}
	checkSummaryMatchesRows(t, body)
}
