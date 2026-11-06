package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// A failed Docker request or kill is not evidence that a container stopped.
func researchTermination(ctx context.Context, cfg ExecutorConfig, job ResearchJob, kill bool) (bool, error) {
	name := "vdc-" + job.ID
	inspect := func() (bool, bool, error) {
		b, err := exec.CommandContext(ctx, "docker", "inspect", name).Output()
		if err != nil {
			return false, false, err
		}
		var rows []struct {
			State struct {
				Status  string
				Running bool
				Pid     int
			}
			Config struct {
				Image  string
				Labels map[string]string
			}
		}
		if err = json.Unmarshal(b, &rows); err != nil {
			return false, false, err
		}
		if len(rows) != 1 || rows[0].Config.Image != cfg.Image || rows[0].Config.Labels["vdc.child"] != job.ID || rows[0].Config.Labels["vdc.task"] != job.TaskID {
			return false, false, fmt.Errorf("exact research container identity is not proven")
		}
		state := rows[0].State
		return (state.Status == "exited" || state.Status == "dead") && !state.Running && state.Pid == 0, state.Running, nil
	}
	stopped, running, err := inspect()
	if err != nil || stopped || !kill || !running {
		return stopped, err
	}
	_ = exec.CommandContext(ctx, "docker", "kill", name).Run()
	stopped, _, err = inspect()
	return stopped, err
}

func (s *Store) researchFailure(id, detail string, terminated bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var job ResearchJob
	if err = get(tx, "delegations", id, &job); err != nil {
		return err
	}
	if job.Status == "completed" {
		return nil
	}
	var a Agent
	if err = get(tx, "agents", id, &a); err != nil {
		return err
	}
	state := "unresolved"
	if terminated {
		state = "failed"
	}
	job.Status = state
	job.Error = detail
	job.Updated = time.Now().UTC()
	a.Status = state
	a.Activity = detail
	a.Heartbeat = job.Updated
	if err = put(tx, NewID(), "delegations", id, "research-reconciler", job); err != nil {
		return err
	}
	if err = put(tx, NewID(), "agents", id, "research-reconciler", a); err != nil {
		return err
	}
	return tx.Commit()
}

// Reconciliation never launches inference or infers absence from an error.
func ReconcileResearch(ctx context.Context, cfg ExecutorConfig, id string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if os.Geteuid() != 0 || !ValidID(id) {
		return fmt.Errorf("operator context and exact child required")
	}
	if cfg.Pricing[researchModel].Input <= 0 || cfg.Pricing[researchModel].Output <= 0 {
		return fmt.Errorf("validated research prices required for reconciliation")
	}
	s, err := Open(filepath.Join(cfg.StateDir, "state", "agents.db"))
	if err != nil {
		return err
	}
	defer s.Close()
	var job ResearchJob
	if err = s.Get("delegations", id, &job); err != nil {
		return err
	}
	if job.Status != "unresolved" {
		return fmt.Errorf("only unresolved child termination can be reconciled")
	}
	stopped, err := researchTermination(ctx, cfg, job, false)
	if err != nil {
		return err
	}
	if !stopped {
		return fmt.Errorf("exact child container termination is not proven")
	}
	var task Task
	if err = s.Get("tasks", job.TaskID, &task); err != nil {
		return err
	}
	var a Agent
	if err = s.Get("agents", id, &a); err != nil {
		return err
	}
	profile := filepath.Join(cfg.StateDir, "research", id, "profile")
	if _, err = observeHermesUsage(s, profile, task, a, cfg.Pricing[researchModel], job.Created.Add(-time.Second)); err != nil {
		return fmt.Errorf("terminated child usage remains unresolved: %w", err)
	}
	return s.researchFailure(id, "Exact container termination and cumulative ledger verified; failed research retained for audit", true)
}
