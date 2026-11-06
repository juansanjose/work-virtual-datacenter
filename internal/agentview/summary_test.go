package agentview

import (
	"encoding/json"
	"reflect"
	"sort"
	"testing"
)

// TestIsActive pins the complete classification truth table directly on the
// helper. The four active registry states must stay active; "registered",
// terminal and unknown values must never be active, and matching stays exact
// (no case folding or whitespace trimming).
func TestIsActive(t *testing.T) {
	active := []string{
		"dispatching",
		"running",
		"working",
		"idle",
	}
	for _, status := range active {
		t.Run("active/"+status, func(t *testing.T) {
			if !IsActive(status) {
				t.Fatalf("IsActive(%q) = false, want true", status)
			}
		})
	}

	inactive := []string{
		"registered",
		"completed",
		"failed",
		"cancelled",
		"blocked",
		"",
		"unknown",
		"RUNNING",
		"Running",
		" idle",
		"idle ",
		"idle\t",
		"running\n",
	}
	for _, status := range inactive {
		t.Run("inactive/"+status, func(t *testing.T) {
			if IsActive(status) {
				t.Fatalf("IsActive(%q) = true, want false", status)
			}
		})
	}
}

func TestSummarizeNilAndEmptyRows(t *testing.T) {
	cases := []struct {
		name string
		rows []map[string]any
	}{
		{name: "nil", rows: nil},
		{name: "empty", rows: []map[string]any{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Summarize(tc.rows)
			if got.TotalAgents != 0 || got.ActiveAgents != 0 || got.StaleAgents != 0 {
				t.Fatalf("Summarize(%s) counters = %+v, want all zero", tc.name, got)
			}
			if got.ByTeam == nil {
				t.Fatalf("Summarize(%s) ByTeam is nil, want empty non-nil map", tc.name)
			}
			if len(got.ByTeam) != 0 {
				t.Fatalf("Summarize(%s) ByTeam = %v, want empty", tc.name, got.ByTeam)
			}

			raw, err := json.Marshal(got)
			if err != nil {
				t.Fatalf("marshal summary: %v", err)
			}
			const want = `{"total_agents":0,"active_agents":0,"stale_agents":0,"by_team":{}}`
			if string(raw) != want {
				t.Fatalf("empty summary JSON = %s, want %s", raw, want)
			}
		})
	}
}

// TestSummarizeChildrenCountedOnce verifies that a child or grandchild row is
// counted exactly once and that parental or unrelated keys cannot inflate the
// totals, because Summarize never recurses into parent/children links.
func TestSummarizeChildrenCountedOnce(t *testing.T) {
	rows := []map[string]any{
		{"team": "go", "status": "running", "stale": false},
		{"team": "go", "status": "working", "stale": false, "parent_id": "parent"},
		{"team": "kubernetes", "status": "idle", "stale": true, "parent_id": "child"},
	}

	got := Summarize(rows)
	if got.TotalAgents != len(rows) {
		t.Fatalf("TotalAgents = %d, want %d (one per row)", got.TotalAgents, len(rows))
	}
	if got.ActiveAgents != 3 {
		t.Fatalf("ActiveAgents = %d, want 3", got.ActiveAgents)
	}
	if got.StaleAgents != 1 {
		t.Fatalf("StaleAgents = %d, want 1", got.StaleAgents)
	}
	wantTeams := map[string]int{"go": 2, "kubernetes": 1}
	if !reflect.DeepEqual(got.ByTeam, wantTeams) {
		t.Fatalf("ByTeam = %v, want %v", got.ByTeam, wantTeams)
	}

	// Adding parent/children metadata must not change the projection.
	withLinks := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		linked := make(map[string]any, len(row)+2)
		for k, v := range row {
			linked[k] = v
		}
		linked["children"] = []string{"a", "b"}
		linked["root_task"] = "task-1"
		withLinks = append(withLinks, linked)
	}
	if linked := Summarize(withLinks); !reflect.DeepEqual(got, linked) {
		t.Fatalf("parent/children metadata changed summary: %+v vs %+v", got, linked)
	}
}

func TestSummarizeMissingTeamOther(t *testing.T) {
	rows := []map[string]any{
		{"team": "go", "status": "running"},
		{"status": "running"},           // team key absent
		{"team": "", "status": "idle"},  // empty team
		{"team": nil, "status": "idle"}, // nil team
		{"team": 123, "status": "idle"}, // non-string team
		{"team": "other", "status": "working"},
	}
	got := Summarize(rows)
	want := map[string]int{"go": 1, "other": 5}
	if !reflect.DeepEqual(got.ByTeam, want) {
		t.Fatalf("ByTeam = %v, want %v", got.ByTeam, want)
	}
	if got.TotalAgents != len(rows) {
		t.Fatalf("TotalAgents = %d, want %d", got.TotalAgents, len(rows))
	}
	sum := 0
	for _, n := range got.ByTeam {
		sum += n
	}
	if sum != got.TotalAgents {
		t.Fatalf("ByTeam sum %d != TotalAgents %d", sum, got.TotalAgents)
	}
}

// TestSummarizeStaleStrictBool pins the strict interface comparison on the
// API-computed "stale" flag: only a real bool true counts, so agentview never
// coerces strings or numbers. Staleness stays orthogonal to activity.
func TestSummarizeStaleStrictBool(t *testing.T) {
	rows := []map[string]any{
		{"team": "go", "status": "running", "stale": true},
		{"team": "go", "status": "completed", "stale": true},
		{"team": "go", "status": "running", "stale": false},
		{"team": "go", "status": "running"}, // stale absent
		{"team": "go", "status": "running", "stale": nil},
		{"team": "go", "status": "running", "stale": "true"},
		{"team": "go", "status": "running", "stale": 1},
		{"team": "go", "status": "running", "stale": 1.0},
	}
	got := Summarize(rows)
	if got.StaleAgents != 2 {
		t.Fatalf("StaleAgents = %d, want 2 (strict bool true only)", got.StaleAgents)
	}
	if got.ActiveAgents != 7 {
		t.Fatalf("ActiveAgents = %d, want 7 (running rows)", got.ActiveAgents)
	}
	if got.TotalAgents != 8 {
		t.Fatalf("TotalAgents = %d, want 8", got.TotalAgents)
	}

	// A terminal row can be stale without becoming active.
	if IsActive("completed") {
		t.Fatal("completed must not be active")
	}
}

// TestSummaryJSONFieldNames guards the API wire shape: the four documented
// fields and a deterministic, sorted by_team object.
func TestSummaryJSONFieldNames(t *testing.T) {
	got := Summarize([]map[string]any{
		{"team": "kubernetes", "status": "idle"},
		{"team": "go", "status": "running"},
		{"team": "compute", "status": "registered"},
	})
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal summary: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	var keys []string
	for k := range decoded {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	wantKeys := []string{"active_agents", "by_team", "stale_agents", "total_agents"}
	if !reflect.DeepEqual(keys, wantKeys) {
		t.Fatalf("summary JSON keys = %v, want %v", keys, wantKeys)
	}

	const wantJSON = `{"total_agents":3,"active_agents":2,"stale_agents":0,"by_team":{"compute":1,"go":1,"kubernetes":1}}`
	if string(raw) != wantJSON {
		t.Fatalf("summary JSON = %s, want %s", raw, wantJSON)
	}
}
