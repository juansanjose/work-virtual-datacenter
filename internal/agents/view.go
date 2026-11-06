package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

// WatchFleet is a read-only terminal view. It never starts or restarts an agent.
func WatchFleet(ctx context.Context, c *Client, team string, out io.Writer) error {
	ProgramStatus(out, "idle", "vdc-fleet")
	if team != "" && !ValidTeam(team) {
		return fmt.Errorf("invalid team")
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		data, err := c.Request(ctx, "GET", "/v1/status", nil)
		fmt.Fprint(out, "\x1b[2J\x1b[H")
		if err != nil {
			ProgramStatus(out, "blocked", "vdc-fleet")
			fmt.Fprintln(out, "Agent status unavailable:", err)
		} else {
			ProgramStatus(out, "idle", "vdc-fleet")
			var status struct {
				Agents   []Agent   `json:"agents"`
				Tasks    []Task    `json:"tasks"`
				Budget   Budget    `json:"budget"`
				Paused   bool      `json:"paused"`
				Observed time.Time `json:"observed_at"`
			}
			if err = json.Unmarshal(data, &status); err != nil {
				return err
			}
			fmt.Fprintf(out, "VDC agents · %s · %s\n\n", team, status.Observed.Format(time.RFC3339))
			fmt.Fprintf(out, "Metered spend $%.4f · reserved $%.2f · remaining $%.2f · unknown cost %d · paused %t\n", status.Budget.SpentUSD, status.Budget.ReservedUSD, status.Budget.RemainingUSD, status.Budget.UnknownSessions, status.Paused)
			fmt.Fprintln(out, "Codex account usage is separate. Registered profiles are not running jobs.")
			fmt.Fprintln(out)
			sort.Slice(status.Agents, func(i, j int) bool { return status.Agents[i].ID < status.Agents[j].ID })
			byID := map[string]Agent{}
			for _, a := range status.Agents {
				byID[a.ID] = a
			}
			for _, a := range status.Agents {
				if team != "" && a.Team != team {
					continue
				}
				state := a.Status
				if a.Stale {
					state += " (stale)"
				}
				depth := 0
				parent := a.ParentID
				seen := map[string]bool{}
				for parent != "" && !seen[parent] && depth < 10 {
					seen[parent] = true
					depth++
					parent = byID[parent].ParentID
				}
				fmt.Fprintf(out, "%s%s [%s] %s\n", strings.Repeat("  ", depth), a.ID, state, a.Model)
				if a.TerminalID != "" {
					fmt.Fprintf(out, "  Herdr: %s/%s\n", a.Machine, a.TerminalID)
				}
				if a.Activity != "" {
					fmt.Fprintf(out, "  %s\n", a.Activity)
				}
			}
			fmt.Fprintln(out, "\nTasks:")
			for _, t := range status.Tasks {
				if team != "" && t.Team != team {
					continue
				}
				fmt.Fprintf(out, "  %s [%s] %s\n", t.ID, t.Status, t.Title)
				if t.Error != "" {
					fmt.Fprintln(out, "   ", t.Error)
				}
				if t.PRURL != "" {
					fmt.Fprintln(out, "   ", t.PRURL)
				}
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
