// Package agentview derives read-only projections, such as fleet summaries,
// from the exact records returned by the Control API. It holds no state and
// never mutates or restarts agents.
package agentview

// IsActive reports whether status is one of the active registry statuses: the
// statuses that mean an agent currently holds or can immediately take work.
// "registered" and terminal states are not active. Staleness is a separate,
// orthogonal projection of the same row.
//
// The active set is intentionally not exposed as a mutable package variable;
// this stateless predicate is the only seam, so callers cannot redefine fleet
// classification at runtime.
func IsActive(status string) bool {
	switch status {
	case "dispatching", "running", "working", "idle":
		return true
	default:
		return false
	}
}

// Summary is the canonical fleet aggregation. Every registry record counts
// exactly once, including registered children; parent totals are never
// expanded or re-counted recursively.
type Summary struct {
	TotalAgents  int            `json:"total_agents"`
	ActiveAgents int            `json:"active_agents"`
	StaleAgents  int            `json:"stale_agents"`
	ByTeam       map[string]int `json:"by_team"`
}

// Summarize aggregates agent rows as returned by the Control API, after the
// API has computed each row's "stale" flag. Rows are counted once each, so a
// child row contributes to the totals without inflating its parent.
//
// ByTeam always contains every team represented by at least one row. It is
// serialized with sorted keys by encoding/json, so responses are
// deterministic. A missing team is bucketed as "other".
func Summarize(rows []map[string]any) Summary {
	s := Summary{ByTeam: map[string]int{}}
	for _, row := range rows {
		s.TotalAgents++
		team, _ := row["team"].(string)
		if team == "" {
			team = "other"
		}
		s.ByTeam[team]++
		status, _ := row["status"].(string)
		if IsActive(status) {
			s.ActiveAgents++
		}
		if row["stale"] == true {
			s.StaleAgents++
		}
	}
	return s
}
