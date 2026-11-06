package agents

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

// Standing checks inspect persisted observations. They never approve tasks or
// start model inference; findings return to the team's coordinator inbox.
type Schedule struct {
	ID             string `json:"id"`
	Team           string `json:"team"`
	Kind           string `json:"kind"` // health (15 minutes) or domain (daily)
	ApprovalDigest string `json:"approval_digest,omitempty"`
	ApprovedBy     string `json:"approved_by,omitempty"`
}

func (s Schedule) Digest() string {
	s.ApprovalDigest, s.ApprovedBy = "", ""
	b, _ := json.Marshal(s)
	d := sha256.Sum256(b)
	return hex.EncodeToString(d[:])
}
func (s Schedule) validate() error {
	if !ValidID(s.ID) || len(s.ID) > 64 || !ValidTeam(s.Team) || s.Team == "coordinator" || (s.Kind != "health" && s.Kind != "domain") {
		return fmt.Errorf("schedule requires an engineering/supervisor team and health/domain kind")
	}
	return nil
}
func (s *Store) ProposeSchedule(policy Schedule, actor string) error {
	if err := policy.validate(); err != nil {
		return err
	}
	policy.ApprovalDigest, policy.ApprovedBy = "", ""
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old Schedule
	if err = get(tx, "schedules", policy.ID, &old); err == nil {
		if old.Digest() == policy.Digest() {
			return nil
		}
		return fmt.Errorf("%w: immutable standing policy", ErrConflict)
	} else if err != ErrNotFound {
		return err
	}
	if err = put(tx, "schedule:propose:"+policy.ID, "schedules", policy.ID, actor, policy); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) ApproveSchedule(id, digest, actor string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var policy Schedule
	if err = get(tx, "schedules", id, &policy); err != nil {
		return err
	}
	if policy.Digest() != digest {
		return fmt.Errorf("%w: exact standing policy digest required", ErrConflict)
	}
	if policy.ApprovalDigest == digest {
		return nil
	}
	policy.ApprovalDigest, policy.ApprovedBy = digest, actor
	if err = put(tx, "schedule:approve:"+id+":"+digest, "schedules", id, actor, policy); err != nil {
		return err
	}
	return tx.Commit()
}

type ScheduledRun struct {
	ID         string    `json:"id"`
	ScheduleID string    `json:"schedule_id"`
	Team       string    `json:"team"`
	Kind       string    `json:"kind"`
	Status     string    `json:"status"`
	Observed   time.Time `json:"observed"`
	Facts      []string  `json:"facts"`
}

func (s *Store) RunSchedules(now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var paused bool
	if err = get(tx, "settings", "paused", &paused); err != nil && err != ErrNotFound {
		return err
	}
	if paused {
		return nil
	}
	policies, err := list(tx, "schedules")
	if err != nil {
		return err
	}
	observations, err := list(tx, "observations")
	if err != nil {
		return err
	}
	agents, err := list(tx, "agents")
	if err != nil {
		return err
	}
	tasks, err := list(tx, "tasks")
	if err != nil {
		return err
	}
	prs, err := list(tx, "prs")
	if err != nil {
		return err
	}
	for _, raw := range policies {
		var policy Schedule
		if err = json.Unmarshal(raw, &policy); err != nil {
			return err
		}
		if policy.validate() != nil || policy.ApprovedBy == "" || policy.ApprovalDigest != policy.Digest() {
			continue
		}
		interval := 15 * time.Minute
		if policy.Kind == "domain" {
			interval = 24 * time.Hour
		}
		id := policy.ID + ":" + now.UTC().Truncate(interval).Format("20060102T1504")
		var existing ScheduledRun
		if err = get(tx, "schedule_runs", id, &existing); err == nil {
			continue
		} else if err != ErrNotFound {
			return err
		}
		run := ScheduledRun{ID: id, ScheduleID: policy.ID, Team: policy.Team, Kind: policy.Kind, Status: "healthy", Observed: now.UTC(), Facts: []string{}}
		sources := []string{"scheduler", "temporal", "nats", "github", "lab-monitoring", "runtime-validation"}
		if policy.Kind == "domain" {
			sources = map[string][]string{"virtualization": {"lab-pve"}, "compute": {"lab-node", "lab-gpu"}, "monitoring": {"lab-monitoring", "lab-tokens"}, "go": {"scheduler", "github"}, "supervisor": {"github"}}[policy.Team]
			if len(sources) == 0 {
				run.Status = "unknown"
				run.Facts = append(run.Facts, "No domain telemetry integration is configured for this team; request fresh evidence before planning changes.")
			}
		}
		for _, source := range sources {
			var found *Observation
			for _, data := range observations {
				var o Observation
				if err = json.Unmarshal(data, &o); err != nil {
					return err
				}
				if o.ID == source {
					found = &o
					break
				}
			}
			status := "unknown"
			if found != nil && !found.Observed.After(now.Add(time.Minute)) && now.Sub(found.Observed) <= 2*time.Minute {
				status = found.Status
			}
			run.Facts = append(run.Facts, source+": "+status)
			if status != "healthy" {
				run.Status = "attention"
			}
		}
		for _, data := range agents {
			var a Agent
			if err = json.Unmarshal(data, &a); err != nil {
				return err
			}
			if a.Team == policy.Team && (a.Status == "running" || a.Status == "working" || a.Status == "idle") && now.Sub(a.Heartbeat) > 90*time.Second {
				run.Status = "attention"
				run.Facts = append(run.Facts, "Stale active agent: "+a.ID)
			}
		}
		teamTasks := map[string]bool{}
		for _, data := range tasks {
			var t Task
			if err = json.Unmarshal(data, &t); err != nil {
				return err
			}
			if t.Team != policy.Team {
				continue
			}
			teamTasks[t.ID] = true
			if t.Status == "blocked" || t.Status == "failed" {
				run.Status = "attention"
				run.Facts = append(run.Facts, "Task "+t.ID+": "+t.Status)
			}
		}
		for _, data := range prs {
			var p PullRequest
			if err = json.Unmarshal(data, &p); err != nil {
				return err
			}
			if (teamTasks[p.TaskID] || policy.Team == "supervisor") && p.State == "open" {
				run.Facts = append(run.Facts, "PR "+p.ID+": checks="+p.Checks+", review="+p.Review)
				if p.Checks == "failed" || p.Review == "changes_requested" {
					run.Status = "attention"
				}
			}
		}
		if err = put(tx, "schedule:run:"+id, "schedule_runs", id, "standing-check", run); err != nil {
			return err
		}
		if policy.Kind == "domain" || run.Status != "healthy" {
			b, _ := json.Marshal(run)
			m := Message{ID: "schedule:" + id, Team: policy.Team, Author: "standing-check", Text: "Read-only scheduled check. These facts do not authorize implementation or deployment. Propose an OpenSpec-backed task for any needed change.\n" + string(b), Created: now.UTC()}
			if err = put(tx, "message:"+m.ID, "messages", m.ID, m.Author, m); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
