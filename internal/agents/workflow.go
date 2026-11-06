package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	enums "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

const AgentQueue = "vdc-agents"

type Activities struct {
	Store *Store
	Herdr Herdr
}
type RuntimeState struct {
	Done    bool
	Success bool
	Unknown bool
	Detail  string
}

func (a *Activities) Launch(ctx context.Context, id string) (string, error) {
	var t Task
	if err := a.Store.Get("tasks", id, &t); err != nil {
		return "", err
	}
	if t.Status != "dispatching" && t.Status != "running" {
		return "", temporal.NewNonRetryableApplicationError("task no longer dispatchable", "policy", nil)
	}
	if t.ApprovalDigest != t.Digest() {
		return "", temporal.NewNonRetryableApplicationError("approval changed", "policy", nil)
	}
	var agent Agent
	err := a.Store.Get("agents", t.AgentID, &agent)
	if err == ErrNotFound {
		agent = Agent{ID: t.AgentID, ParentID: "engineer-" + t.Team, RootTask: t.ID, Team: t.Team, Runtime: "hermes", Model: "deepseek/deepseek-v4.1-flash-1017", Status: "registered", Machine: "r640", Heartbeat: time.Now().UTC()}
		if err = a.Store.Put("register:"+t.AgentID, "agents", t.AgentID, "scheduler", agent); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	if agent.RootTask != t.ID || agent.Team != t.Team || agent.Runtime != "hermes" || agent.Model != "deepseek/deepseek-v4.1-flash-1017" || agent.Machine != "r640" {
		return "", temporal.NewNonRetryableApplicationError("registered runtime identity collision", "policy", nil)
	}
	terminal, err := a.Herdr.Launch(ctx, t)
	if err != nil {
		return "", err
	}
	if err = a.Store.attachRuntime(agent.ID, terminal.ID); err != nil {
		return "", err
	}
	if err = a.Store.Transition(t.ID, "running", "", "scheduler"); err != nil {
		return "", err
	}
	return terminal.ID, nil
}

func (a *Activities) Observe(ctx context.Context, id string) (RuntimeState, error) {
	var t Task
	if err := a.Store.Get("tasks", id, &t); err != nil {
		return RuntimeState{}, err
	}
	var agent Agent
	if err := a.Store.Get("agents", t.AgentID, &agent); err != nil {
		return RuntimeState{}, err
	}
	activity.RecordHeartbeat(ctx, id)
	if t.Status == "cancelled" {
		if agent.TerminalID != "" {
			if _, err := a.Herdr.command(ctx, "kill", agent.TerminalID); err != nil {
				return RuntimeState{Unknown: true, Detail: err.Error()}, nil
			}
		}
		return RuntimeState{Done: true, Detail: "cancelled by operator"}, nil
	}
	terminal, err := a.Herdr.Inspect(ctx, agent.TerminalID)
	if err != nil {
		return RuntimeState{Unknown: true, Detail: err.Error()}, nil
	}
	if terminal.State == "live" {
		if !terminalHasDriver(terminal, "execute", "--task", t.ID) {
			return RuntimeState{Unknown: true, Detail: "expected worker driver is not observed; terminal may have restored a shell"}, nil
		}
		if err = a.Store.touchRuntime(agent.ID, agent.TerminalID); err != nil {
			return RuntimeState{}, err
		}
		return RuntimeState{}, nil
	}
	if terminal.State != "finished" {
		return RuntimeState{Unknown: true, Detail: "unrecognized terminal state"}, nil
	}
	// The runtime may have completed while Core was being inspected.
	if err = a.Store.Get("agents", t.AgentID, &agent); err != nil {
		return RuntimeState{}, err
	}
	// Only a recorded engine terminal result plus normal process exit proves success.
	success := terminal.ExitCode != nil && *terminal.ExitCode == 0 && agent.Status == "completed" && agent.SessionID != ""
	return RuntimeState{Done: true, Success: success, Detail: terminal.Reason}, nil
}

func (a *Activities) Finish(ctx context.Context, id string, result RuntimeState) error {
	var t Task
	if err := a.Store.Get("tasks", id, &t); err != nil {
		return err
	}
	if t.Status == "cancelled" {
		return nil
	}
	if result.Success {
		children, err := a.Store.List("delegations")
		if err != nil {
			return err
		}
		for _, raw := range children {
			var child ResearchJob
			if err = json.Unmarshal(raw, &child); err != nil {
				return err
			}
			if child.TaskID == t.ID && childHoldsLease(child.Status) {
				result.Success = false
				result.Unknown = true
				result.Detail = "research child outcome unresolved; reconcile before review"
			}
		}
	}
	state := "failed"
	if result.Success {
		state = "review"
		result.Detail = ""
	}
	if result.Unknown {
		state = "blocked"
	}
	return a.Store.Transition(id, state, result.Detail, "scheduler")
}

func AgentTaskWorkflow(ctx workflow.Context, id string) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: time.Minute, HeartbeatTimeout: 30 * time.Second, RetryPolicy: &temporal.RetryPolicy{InitialInterval: 5 * time.Second, MaximumAttempts: 3}})
	var terminal string
	if err := workflow.ExecuteActivity(ctx, "AgentLaunch", id).Get(ctx, &terminal); err != nil {
		_ = workflow.ExecuteActivity(ctx, "AgentFinish", id, RuntimeState{Unknown: true, Detail: "launch unresolved: " + err.Error()}).Get(ctx, nil)
		return err
	}
	return observeAgentWorkflow(ctx, id)
}

func AgentReconcileWorkflow(ctx workflow.Context, id string) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: time.Minute, HeartbeatTimeout: 30 * time.Second, RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 3}})
	return observeAgentWorkflow(ctx, id)
}

func observeAgentWorkflow(ctx workflow.Context, id string) error {
	deadline := workflow.Now(ctx).Add(35 * time.Minute)
	for workflow.Now(ctx).Before(deadline) {
		var state RuntimeState
		if err := workflow.ExecuteActivity(ctx, "AgentObserve", id).Get(ctx, &state); err != nil {
			return err
		}
		if state.Done {
			return workflow.ExecuteActivity(ctx, "AgentFinish", id, state).Get(ctx, nil)
		}
		if err := workflow.Sleep(ctx, 5*time.Second); err != nil {
			return err
		}
	}
	return workflow.ExecuteActivity(ctx, "AgentFinish", id, RuntimeState{Unknown: true, Detail: "runtime deadline exceeded; reconcile terminal before retry"}).Get(ctx, nil)
}

type Scheduler struct {
	Store    *Store
	Temporal client.Client
	Herdr    Herdr
	Enabled  bool
	GateFile string
}

func (s *Scheduler) Tick(ctx context.Context) error {
	if !s.Enabled {
		return nil
	}
	if s.GateFile == "" {
		return fmt.Errorf("dispatch requires validated runtime gate file")
	}
	data, err := os.ReadFile(s.GateFile)
	if err != nil {
		return fmt.Errorf("runtime gate: %w", err)
	}
	var gate struct {
		Enabled              bool      `json:"enabled"`
		ValidatedAt          time.Time `json:"validated_at"`
		Model                string    `json:"model"`
		Image                string    `json:"image"`
		MetadataError        string    `json:"metadata_error"`
		InferenceValidatedAt time.Time `json:"inference_validated_at"`
	}
	if err = json.Unmarshal(data, &gate); err != nil {
		return err
	}
	if !gate.Enabled || gate.MetadataError != "" || gate.Model != "deepseek/deepseek-v4.1-flash-1017" || !strings.Contains(gate.Image, "@sha256:") || time.Since(gate.ValidatedAt) > 24*time.Hour || gate.ValidatedAt.After(time.Now().Add(time.Minute)) {
		observe(s.Store, "runtime-validation", "direct-nous-metadata", "unknown", "Pinned runtime metadata validation is missing, failed or expired", time.Now())
		return fmt.Errorf("runtime/model/image validation missing or expired")
	}
	if gate.InferenceValidatedAt.IsZero() {
		gate.InferenceValidatedAt = gate.ValidatedAt
	}
	observe(s.Store, "runtime-validation", "direct-nous-metadata", "healthy", fmt.Sprintf("Pinned runtime readiness valid; metadata/preflight validation=%s, inference preflight=%s", gate.ValidatedAt.Format(time.RFC3339), gate.InferenceValidatedAt.Format(time.RFC3339)), time.Now())
	if err = checkHeadroom(); err != nil {
		return err
	}
	raw, err := s.Store.List("tasks")
	if err != nil {
		return err
	}
	for _, b := range raw {
		var t Task
		if err = json.Unmarshal(b, &t); err != nil {
			return err
		}
		if t.Status == "running" && t.Error == "launch reconciled" {
			_, e := s.Temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "reconcile:" + t.WorkflowID, TaskQueue: AgentQueue, WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE}, AgentReconcileWorkflow, t.ID)
			if e != nil && !temporal.IsWorkflowExecutionAlreadyStartedError(e) {
				return e
			}
			continue
		}
		if t.Status == "blocked" && strings.HasPrefix(t.Error, "launch unresolved:") && t.ApprovalDigest == t.Digest() {
			terminal, e := s.Herdr.Inspect(ctx, "vdc-"+t.RuntimeKey())
			if e != nil {
				continue
			}
			if terminal.Name != "vdc-"+t.RuntimeKey() {
				continue
			}
			if e = s.Store.ReconcileLaunch(t.ID, terminal.ID); e != nil {
				return e
			}
			_, e = s.Temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "reconcile:" + t.WorkflowID, TaskQueue: AgentQueue, WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE}, AgentReconcileWorkflow, t.ID)
			if e != nil && !temporal.IsWorkflowExecutionAlreadyStartedError(e) {
				return e
			}
			continue
		}
		if t.Status == "changes_requested" && t.Attempt >= 3 {
			if err = s.Store.Transition(t.ID, "blocked", "three unsuccessful implementation rounds; operator intervention required", "scheduler"); err != nil {
				return err
			}
			continue
		}
		if t.Status == "approved" || t.Status == "changes_requested" {
			id := t.ID
			t, err = s.Store.Admit(t.ID, time.Now())
			if err != nil {
				if e := s.Store.AdmissionWait(id, err.Error()); e != nil {
					return e
				}
				continue
			}
		}
		if t.Status != "dispatching" {
			continue
		}
		// A stable workflow ID with reject-duplicate policy also covers a crash after admission.
		_, err = s.Temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: t.WorkflowID, TaskQueue: AgentQueue, WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE}, AgentTaskWorkflow, t.ID)
		if err != nil && !temporal.IsWorkflowExecutionAlreadyStartedError(err) {
			return err
		}
	}
	return nil
}

func checkHeadroom() error {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "MemAvailable:") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				return fmt.Errorf("invalid memory observation")
			}
			kb, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil {
				return err
			}
			if kb < 10*1024*1024 {
				return fmt.Errorf("insufficient host headroom for a 2 GiB worker")
			}
			return nil
		}
	}
	return fmt.Errorf("host memory unavailable")
}

func StartTemporalWorker(c client.Client, a *Activities) (worker.Worker, error) {
	w := worker.New(c, AgentQueue, worker.Options{MaxConcurrentActivityExecutionSize: 8})
	w.RegisterWorkflow(AgentTaskWorkflow)
	w.RegisterWorkflow(AgentReconcileWorkflow)
	w.RegisterActivityWithOptions(a.Launch, activity.RegisterOptions{Name: "AgentLaunch"})
	w.RegisterActivityWithOptions(a.Observe, activity.RegisterOptions{Name: "AgentObserve"})
	w.RegisterActivityWithOptions(a.Finish, activity.RegisterOptions{Name: "AgentFinish"})
	if err := w.Start(); err != nil {
		return nil, err
	}
	return w, nil
}
