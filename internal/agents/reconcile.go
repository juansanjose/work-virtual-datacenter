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

// ReconcileRuntime replays a completed container's original transcript. It never
// launches inference and requires both a normal container exit and engine result.
func ReconcileRuntime(ctx context.Context, cfg ExecutorConfig, id string) error {
	if !ValidID(id) {
		return fmt.Errorf("invalid task")
	}
	s, err := Open(filepath.Join(cfg.StateDir, "state", "agents.db"))
	if err != nil {
		return err
	}
	defer s.Close()
	var t Task
	if err = s.Get("tasks", id, &t); err != nil {
		return err
	}
	if t.ApprovalDigest != t.Digest() || (t.Status != "failed" && t.Status != "blocked") {
		return fmt.Errorf("only unresolved approved execution can be reconciled")
	}
	b, err := exec.CommandContext(ctx, "docker", "inspect", "vdc-task-"+t.RuntimeKey()).Output()
	if err != nil {
		return err
	}
	var containers []struct {
		State struct {
			Status   string
			ExitCode int
		}
		Config struct {
			Image  string
			Labels map[string]string
		}
	}
	if err = json.Unmarshal(b, &containers); err != nil {
		return err
	}
	if len(containers) != 1 || containers[0].State.Status != "exited" || containers[0].State.ExitCode != 0 || containers[0].Config.Image != cfg.Image || containers[0].Config.Labels["vdc.task"] != t.ID {
		return fmt.Errorf("normal exit from the exact task container not proven")
	}
	var agent Agent
	if err = s.Get("agents", t.AgentID, &agent); err != nil {
		return err
	}
	original := filepath.Join(cfg.StateDir, "artifacts", t.ID, fmt.Sprintf("attempt-%d", t.Attempt), "runtime.jsonl")
	file, err := os.Open(original)
	if err != nil {
		return err
	}
	defer file.Close()
	replay := filepath.Join(cfg.StateDir, "artifacts", t.ID, fmt.Sprintf("attempt-%d", t.Attempt), "reconciled.jsonl")
	if err = FollowRuntimePriced(s, agent, file, replay, cfg.Pricing[agent.Model]); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current Task
	if err = get(tx, "tasks", t.ID, &current); err != nil {
		return err
	}
	if current.Digest() != t.Digest() || current.Attempt != t.Attempt || current.Status != t.Status {
		return ErrConflict
	}
	children, err := list(tx, "delegations")
	if err != nil {
		return err
	}
	for _, raw := range children {
		var child ResearchJob
		if err = json.Unmarshal(raw, &child); err != nil {
			return err
		}
		if child.TaskID == t.ID && childHoldsLease(child.Status) {
			return fmt.Errorf("%w: child termination remains unresolved", ErrConflict)
		}
	}
	current.Status = "review"
	current.Error = ""
	current.Updated = time.Now().UTC()
	if err = put(tx, NewID(), "tasks", id, "runtime-reconciler", current); err != nil {
		return err
	}
	return tx.Commit()
}
