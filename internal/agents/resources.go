package agents

import (
	"database/sql"
	"encoding/json"
)

// implementationUse includes reserved child capacity and unresolved runtimes.
// skip replaces one task's existing leases during verified launch recovery.
func implementationUse(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, skip string) (int, map[string]bool, error) {
	tasks, err := list(q, "tasks")
	if err != nil {
		return 0, nil, err
	}
	reserved := map[string]bool{}
	byID := map[string]Task{}
	teams := map[string]bool{}
	used := 0
	for _, row := range tasks {
		var t Task
		if err = json.Unmarshal(row, &t); err != nil {
			return 0, nil, err
		}
		byID[t.ID] = t
		if t.ID != skip && (t.Status == "dispatching" || t.Status == "running") {
			used += workerSlots(t)
			reserved[t.ID] = true
			teams[t.Team] = true
		}
	}
	counted := map[string]bool{}
	agents, err := list(q, "agents")
	if err != nil {
		return 0, nil, err
	}
	for _, row := range agents {
		var a Agent
		if err = json.Unmarshal(row, &a); err != nil {
			return 0, nil, err
		}
		if a.RootTask != skip && a.Runtime == "hermes" && a.RootTask != "" && !reserved[a.RootTask] && (a.Status == "registered" || a.Status == "running" || a.Status == "working") {
			used++
			counted[a.ID] = true
			if t, ok := byID[a.RootTask]; !ok || t.AgentID == a.ID {
				teams[a.Team] = true
			}
		}
	}
	children, err := list(q, "delegations")
	if err != nil {
		return 0, nil, err
	}
	for _, row := range children {
		var child ResearchJob
		if err = json.Unmarshal(row, &child); err != nil {
			return 0, nil, err
		}
		if child.TaskID != skip && !reserved[child.TaskID] && !counted[child.ID] && (child.Status == "registered" || child.Status == "running") {
			used++
		}
	}
	return used, teams, nil
}
