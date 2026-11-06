package agents

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/juansanjose/virtual-datacenter/internal/agentview"
)

type Principal struct{ Name, Token, Role, AgentID string }
type API struct {
	Store      *Store
	Principals []Principal
	Now        func() time.Time
}

func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func (a *API) now() time.Time {
	if a.Now != nil {
		return a.Now().UTC()
	}
	return time.Now().UTC()
}
func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/healthz" {
		if err := a.Store.db.PingContext(r.Context()); err != nil {
			respond(w, 503, map[string]string{"status": "unavailable"})
			return
		}
		respond(w, 200, map[string]string{"status": "ok"})
		return
	}
	var p Principal
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	for _, candidate := range a.Principals {
		if token != "" && candidate.Token != "" && subtle.ConstantTimeCompare([]byte(token), []byte(candidate.Token)) == 1 {
			p = candidate
			break
		}
	}
	if p.Name == "" {
		respond(w, 401, map[string]string{"error": "authentication required"})
		return
	}
	if r.URL.Path == "/metrics" && r.Method == "GET" {
		a.metrics(w)
		return
	}
	if r.Method == "GET" {
		a.read(w, r)
		return
	}
	if r.Method != "POST" {
		respond(w, 405, map[string]string{"error": "method not allowed"})
		return
	}
	if p.Role == "read" {
		respond(w, 403, map[string]string{"error": "read-only principal"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := a.write(w, r, p); err != nil {
		code := 400
		if errors.Is(err, ErrConflict) {
			code = 409
		}
		if errors.Is(err, ErrNotFound) {
			code = 404
		}
		if errors.Is(err, errForbidden) {
			code = 403
		}
		respond(w, code, map[string]string{"error": err.Error()})
	}
}
func respond(w http.ResponseWriter, code int, v any) {
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func decode(r *http.Request, out any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return fmt.Errorf("expected one JSON object")
	}
	return nil
}

var errForbidden = errors.New("operation requires operator authority")

func operator(p Principal) error {
	if p.Role != "operator" {
		return errForbidden
	}
	return nil
}

func (a *API) read(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/v1/")
	if path == "status" {
		result := map[string]any{"observed_at": a.now(), "sources": map[string]string{"execution": "temporal", "registry": "sqlite", "prs": "github", "lab": "prometheus"}}
		var agentRows []map[string]any
		for _, kind := range []string{"agents", "tasks", "prs", "observations", "delegations", "deployments", "schedules", "schedule_runs"} {
			v, err := a.records(kind)
			if err != nil {
				respond(w, 500, map[string]string{"error": err.Error()})
				return
			}
			if kind == "agents" {
				agentRows = v
			}
			result[kind] = v
		}
		// The summary is derived from the same rows returned above, so its
		// counts and the computed stale flags can never disagree.
		result["summary"] = agentview.Summarize(agentRows)
		b, err := a.Store.Budget(a.now().Format("2006-01-02"))
		if err != nil {
			respond(w, 500, map[string]string{"error": err.Error()})
			return
		}
		result["budget"] = b
		var paused bool
		_ = a.Store.Get("settings", "paused", &paused)
		result["paused"] = paused
		respond(w, 200, result)
		return
	}
	if path == "usage" {
		v, err := a.Store.List("usage")
		if err != nil {
			respond(w, 500, map[string]string{"error": err.Error()})
			return
		}
		b, err := a.Store.Budget(a.now().Format("2006-01-02"))
		if err != nil {
			respond(w, 500, map[string]string{"error": err.Error()})
			return
		}
		sessions := []json.RawMessage{}
		for _, raw := range v {
			var u Usage
			if err = json.Unmarshal(raw, &u); err != nil {
				respond(w, 500, map[string]string{"error": err.Error()})
				return
			}
			team, model := r.URL.Query().Get("team"), r.URL.Query().Get("model")
			if team != "" && team != "all" && team != ".*" && u.Team != team {
				continue
			}
			if model != "" && model != "all" && model != ".*" && u.Model != model {
				continue
			}
			sessions = append(sessions, raw)
		}
		respond(w, 200, map[string]any{"budget": b, "sessions": sessions})
		return
	}
	if path == "events" {
		after, err := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		if r.URL.Query().Get("after") == "" {
			after = 0
			err = nil
		}
		if err != nil || after < 0 {
			respond(w, 400, map[string]string{"error": "invalid cursor"})
			return
		}
		v, err := a.Store.Events(after)
		if err != nil {
			respond(w, 500, map[string]string{"error": err.Error()})
			return
		}
		respond(w, 200, v)
		return
	}
	parts := strings.Split(path, "/")
	kind := parts[0]
	switch kind {
	case "agents", "tasks", "messages", "prs", "observations", "reviews", "checks", "delegations", "deployments", "schedules", "schedule_runs", "review_threads":
	default:
		respond(w, 404, map[string]string{"error": "unknown endpoint"})
		return
	}
	v, err := a.records(kind)
	if err != nil {
		respond(w, 500, map[string]string{"error": err.Error()})
		return
	}
	filtered := []map[string]any{}
	for _, row := range v {
		if len(parts) > 1 && row["id"] != parts[1] {
			continue
		}
		if team := r.URL.Query().Get("team"); team != "" && team != "all" && team != ".*" && row["team"] != team {
			continue
		}
		if task := r.URL.Query().Get("task_id"); task != "" && row["task_id"] != task && row["root_task"] != task {
			continue
		}
		filtered = append(filtered, row)
	}
	if len(parts) > 1 {
		if len(filtered) == 0 {
			respond(w, 404, map[string]string{"error": "not found"})
			return
		}
		respond(w, 200, filtered[0])
		return
	}
	respond(w, 200, filtered)
}
func (a *API) records(kind string) ([]map[string]any, error) {
	raw, err := a.Store.List(kind)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, b := range raw {
		var row map[string]any
		if err = json.Unmarshal(b, &row); err != nil {
			return nil, err
		}
		if kind == "agents" {
			stamp, _ := row["heartbeat"].(string)
			t, e := time.Parse(time.RFC3339Nano, stamp)
			status, _ := row["status"].(string)
			row["stale"] = (e != nil || a.now().Sub(t) > 90*time.Second) && (status == "running" || status == "working" || status == "idle" || status == "unresolved")
		}
		if kind == "review_threads" {
			row["id"] = row["task_id"]
			if id, ok := row["task_id"].(string); ok {
				var task Task
				if a.Store.Get("tasks", id, &task) == nil {
					row["team"] = task.Team
				}
			}
		}
		if kind == "prs" {
			if id, ok := row["task_id"].(string); ok {
				var task Task
				if err := a.Store.Get("tasks", id, &task); err == nil {
					row["team"] = task.Team
				}
			}
		}
		if kind == "observations" {
			stamp, _ := row["observed"].(string)
			t, e := time.Parse(time.RFC3339Nano, stamp)
			row["stale"] = e != nil || a.now().Sub(t) > 2*time.Minute
		}
		if kind == "tasks" {
			var t Task
			if err = json.Unmarshal(b, &t); err != nil {
				return nil, err
			}
			row["digest"] = t.Digest()
		}
		if kind == "deployments" {
			var d Deployment
			if err = json.Unmarshal(b, &d); err != nil {
				return nil, err
			}
			row["digest"] = d.Digest()
			row["authorized"] = d.AuthorizesDeployment(d.Commit, d.Artifact, d.Action, d.Targets, a.now())
			row["execution_enabled"] = false
		}
		if kind == "schedules" {
			var policy Schedule
			if err = json.Unmarshal(b, &policy); err != nil {
				return nil, err
			}
			row["digest"] = policy.Digest()
		}
		out = append(out, row)
	}
	return out, nil
}

func (a *API) write(w http.ResponseWriter, r *http.Request, p Principal) error {
	path := strings.TrimPrefix(r.URL.Path, "/v1/")
	parts := strings.Split(path, "/")
	eventID := r.Header.Get("Idempotency-Key")
	if eventID == "" {
		eventID = NewID()
	}
	if !ValidID(eventID) {
		return fmt.Errorf("invalid idempotency key")
	}
	if path == "schedules" {
		if p.Role != "coordinator" && p.Role != "operator" {
			return errForbidden
		}
		var policy Schedule
		if err := decode(r, &policy); err != nil {
			return err
		}
		if err := a.Store.ProposeSchedule(policy, p.Name); err != nil {
			return err
		}
		respond(w, 201, map[string]string{"id": policy.ID, "digest": policy.Digest()})
		return nil
	}
	if len(parts) == 3 && parts[0] == "schedules" && parts[2] == "approve" {
		if err := operator(p); err != nil {
			return err
		}
		var req struct {
			Digest string `json:"digest"`
		}
		if err := decode(r, &req); err != nil {
			return err
		}
		if err := a.Store.ApproveSchedule(parts[1], req.Digest, p.Name); err != nil {
			return err
		}
		respond(w, 200, map[string]bool{"approved": true})
		return nil
	}
	if path == "deployments" {
		if p.Role != "coordinator" && p.Role != "operator" {
			return errForbidden
		}
		var d Deployment
		if err := decode(r, &d); err != nil {
			return err
		}
		if err := a.Store.ProposeDeployment(d, p.Name, a.now()); err != nil {
			return err
		}
		respond(w, 201, map[string]string{"id": d.ID, "digest": d.Digest()})
		return nil
	}
	if len(parts) == 3 && parts[0] == "deployments" && parts[2] == "approve" {
		if err := operator(p); err != nil {
			return err
		}
		var req struct {
			Digest string `json:"digest"`
		}
		if err := decode(r, &req); err != nil {
			return err
		}
		if err := a.Store.ApproveDeployment(parts[1], req.Digest, p.Name, a.now()); err != nil {
			return err
		}
		respond(w, 200, map[string]bool{"authorized": true, "execution_enabled": false})
		return nil
	}
	if path == "tasks" {
		if p.Role != "coordinator" && p.Role != "operator" {
			return errForbidden
		}
		var t Task
		if err := decode(r, &t); err != nil {
			return err
		}
		if err := a.Store.CreateTask(t, p.Name); err != nil {
			return err
		}
		respond(w, 201, map[string]string{"id": t.ID})
		return nil
	}
	if len(parts) == 3 && parts[0] == "tasks" {
		if err := operator(p); err != nil {
			return err
		}
		switch parts[2] {
		case "approve":
			var req struct {
				Digest string `json:"digest"`
			}
			if err := decode(r, &req); err != nil {
				return err
			}
			if err := a.Store.ApproveTask(parts[1], req.Digest, p.Name); err != nil {
				return err
			}
		case "cancel":
			if err := a.Store.Transition(parts[1], "cancelled", "cancelled by operator", p.Name); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown task operation")
		}
		respond(w, 200, map[string]string{"status": "ok"})
		return nil
	}
	if path == "pause" || path == "resume" {
		if err := operator(p); err != nil {
			return err
		}
		if err := a.Store.Put(eventID, "settings", "paused", p.Name, path == "pause"); err != nil {
			return err
		}
		respond(w, 200, map[string]bool{"paused": path == "pause"})
		return nil
	}
	if path == "agents" {
		if p.Role != "coordinator" && p.Role != "operator" {
			return errForbidden
		}
		var agent Agent
		if err := decode(r, &agent); err != nil {
			return err
		}
		if p.Role == "coordinator" && (agent.Machine != "local" || agent.Runtime != "codex" || !strings.HasPrefix(agent.ID, "console-")) {
			return errForbidden
		}
		if !ValidID(agent.ID) || !ValidTeam(agent.Team) || (agent.Runtime != "codex" && agent.Runtime != "hermes") || agent.Model == "" {
			return fmt.Errorf("invalid agent identity, runtime or model")
		}
		if agent.ParentID != "" {
			var parent Agent
			if err := a.Store.Get("agents", agent.ParentID, &parent); err != nil {
				return fmt.Errorf("parent: %w", err)
			}
			if parent.RootTask != "" && parent.RootTask != agent.RootTask {
				return fmt.Errorf("child must retain parent's root task")
			}
		}
		var existing Agent
		if err := a.Store.Get("agents", agent.ID, &existing); err == nil {
			if existing.ParentID == agent.ParentID && existing.RootTask == agent.RootTask && existing.Team == agent.Team && existing.Runtime == agent.Runtime && existing.Model == agent.Model && existing.Machine == agent.Machine {
				respond(w, 200, existing)
				return nil
			}
			return fmt.Errorf("%w: agent identity already registered", ErrConflict)
		} else if !errors.Is(err, ErrNotFound) {
			return err
		}
		agent.Status = "registered"
		agent.Owner = p.Name
		agent.Heartbeat = a.now()
		agent.Stale = false
		if err := a.Store.Put(eventID, "agents", agent.ID, p.Name, agent); err != nil {
			return err
		}
		respond(w, 201, agent)
		return nil
	}
	if len(parts) == 3 && parts[0] == "agents" && parts[2] == "heartbeat" {
		if p.Role != "operator" && p.Role != "coordinator" && (p.Role != "worker" || p.AgentID != parts[1]) {
			return errForbidden
		}
		var req struct {
			Status     string `json:"status"`
			Activity   string `json:"activity"`
			SessionID  string `json:"session_id"`
			TerminalID string `json:"terminal_id"`
		}
		if err := decode(r, &req); err != nil {
			return err
		}
		switch req.Status {
		case "working", "running", "idle", "blocked", "completed", "failed":
		default:
			return fmt.Errorf("invalid agent status")
		}
		var agent Agent
		if err := a.Store.Get("agents", parts[1], &agent); err != nil {
			return err
		}
		if p.Role != "operator" && (p.Role != "worker" || p.AgentID != agent.ID) && (p.Role != "coordinator" || agent.Owner != p.Name || agent.Machine != "local" || agent.Runtime != "codex") {
			return errForbidden
		}
		agent.Status = req.Status
		agent.Activity = req.Activity
		agent.Heartbeat = a.now()
		if req.SessionID != "" {
			agent.SessionID = req.SessionID
		}
		if req.TerminalID != "" {
			agent.TerminalID = req.TerminalID
		}
		if err := a.Store.Put(eventID, "agents", agent.ID, p.Name, agent); err != nil {
			return err
		}
		respond(w, 200, agent)
		return nil
	}
	if path == "messages" {
		var m Message
		if err := decode(r, &m); err != nil {
			return err
		}
		if !ValidID(m.ID) || !ValidTeam(m.Team) || strings.TrimSpace(m.Text) == "" {
			return fmt.Errorf("invalid message")
		}
		if p.Role == "worker" {
			var agent Agent
			if err := a.Store.Get("agents", p.AgentID, &agent); err != nil {
				return err
			}
			if agent.Team != m.Team || agent.RootTask != m.TaskID {
				return errForbidden
			}
		}
		// Timestamp and author are derived, not assertions supplied by an agent.
		m.Author = p.Name
		m.Created = a.now()
		stored, err := a.Store.Message(m)
		if err != nil {
			return err
		}
		respond(w, 201, stored)
		return nil
	}
	if path == "usage" {
		if p.Role != "worker" && p.Role != "operator" && p.Role != "coordinator" {
			return errForbidden
		}
		var u Usage
		if err := decode(r, &u); err != nil {
			return err
		}
		if p.Role == "coordinator" {
			var agent Agent
			if err := a.Store.Get("agents", u.AgentID, &agent); err != nil {
				return err
			}
			if agent.Owner != p.Name || agent.Machine != "local" || agent.Runtime != "codex" || u.Billing != "account" || u.CostUSD != nil || u.CostKind != "unavailable" || agent.SessionID != u.SessionID {
				return errForbidden
			}
		}
		if p.Role == "worker" && u.AgentID != p.AgentID {
			return errForbidden
		}
		if u.Observed.IsZero() {
			u.Observed = a.now()
		}
		if err := a.Store.RecordUsage(eventID, u); err != nil {
			return err
		}
		respond(w, 200, map[string]string{"status": "ok"})
		return nil
	}
	return fmt.Errorf("unknown operation")
}

func (a *API) metrics(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	fmt.Fprintln(w, "# HELP vdc_agents_api_up Agent control API health.\n# TYPE vdc_agents_api_up gauge\nvdc_agents_api_up 1")
	for _, kind := range []string{"agents", "tasks", "prs"} {
		rows, err := a.records(kind)
		if err != nil {
			fmt.Fprintln(w, "vdc_agents_projection_error 1")
			return
		}
		counts := map[string]int{}
		failedChecks := map[string]int{}
		if kind == "prs" {
			for _, team := range append(append([]string{}, Teams...), "supervisor", "coordinator", "other") {
				failedChecks[team] = 0
			}
		}
		for _, row := range rows {
			team, _ := row["team"].(string)
			if !ValidTeam(team) {
				team = "other"
			}
			status, _ := row["status"].(string)
			if kind == "prs" {
				status, _ = row["state"].(string)
				if (status == "open" || status == "draft") && row["checks"] == "failed" {
					failedChecks[team]++
				}
			}
			if row["stale"] == true {
				status = "stale"
			}
			switch status {
			case "registered", "proposed", "approved", "dispatching", "running", "working", "idle", "blocked", "completed", "cancelled", "failed", "stale", "open", "closed", "merged", "draft", "review", "changes_requested", "ready", "unresolved":
			default:
				status = "unknown"
			}
			counts[team+"\x00"+status]++
		}
		for key, n := range counts {
			p := strings.Split(key, "\x00")
			fmt.Fprintf(w, "vdc_agents_%s{team=%q,state=%q} %d\n", kind, p[0], p[1], n)
		}
		for team, n := range failedChecks {
			fmt.Fprintf(w, "vdc_agents_pr_failed_checks{team=%q} %d\n", team, n)
		}
	}
	b, err := a.Store.Budget(a.now().Format("2006-01-02"))
	if err != nil {
		return
	}
	fmt.Fprintf(w, "vdc_agents_spent_usd %g\nvdc_agents_reserved_usd %g\nvdc_agents_budget_remaining_usd %g\nvdc_agents_unknown_cost_sessions %d\nvdc_agents_codex_account_tokens %d\n", b.SpentUSD, b.ReservedUSD, b.RemainingUSD, b.UnknownSessions, b.AccountTokens)
	for category, bucket := range b.Categories {
		for kind, value := range map[string]float64{"limit": bucket.LimitUSD, "spent": bucket.SpentUSD, "reserved": bucket.ReservedUSD, "remaining": bucket.RemainingUSD} {
			fmt.Fprintf(w, "vdc_agents_budget_category_usd{category=%q,kind=%q} %g\n", category, kind, value)
		}
	}
	observations, err := a.records("observations")
	if err == nil {
		for _, row := range observations {
			id, _ := row["id"].(string)
			switch id {
			case "lab-node", "lab-pve", "lab-gpu", "lab-tokens", "lab-monitoring", "nats", "temporal", "scheduler", "github", "runtime-validation":
			default:
				continue
			}
			stamp, _ := row["observed"].(string)
			at, e := time.Parse(time.RFC3339Nano, stamp)
			if e == nil {
				fmt.Fprintf(w, "vdc_agents_source_observed_seconds{source=%q} %d\n", id, at.Unix())
			}
			healthy := 0
			if row["status"] == "healthy" && row["stale"] != true {
				healthy = 1
			}
			fmt.Fprintf(w, "vdc_agents_source_healthy{source=%q} %d\n", id, healthy)
		}
	}
	usage, err := a.Store.List("usage")
	if err == nil {
		type totals struct {
			input, output, cache int64
			cost                 float64
		}
		aggregate := map[string]totals{}
		for _, raw := range usage {
			var u Usage
			if json.Unmarshal(raw, &u) != nil {
				continue
			}
			model := u.Model
			switch model {
			case "qwen/qwen3.8-flash", "deepseek/deepseek-v4.1-flash-1017", "gpt-6.1-sol":
			default:
				model = "other"
			}
			team := u.Team
			if !ValidTeam(team) {
				team = "other"
			}
			key := team + "\x00" + model
			v := aggregate[key]
			v.input += u.Input
			v.output += u.Output
			v.cache += u.CacheRead
			if u.Day == b.Day && u.CostUSD != nil && u.Billing == "metered" {
				v.cost += *u.CostUSD
			}
			aggregate[key] = v
		}
		for key, v := range aggregate {
			parts := strings.Split(key, "\x00")
			fmt.Fprintf(w, "vdc_agents_tokens_total{team=%q,model=%q,direction=\"input\"} %d\nvdc_agents_tokens_total{team=%q,model=%q,direction=\"output\"} %d\nvdc_agents_daily_cost_usd{team=%q,model=%q} %g\n", parts[0], parts[1], v.input, parts[0], parts[1], v.output, parts[0], parts[1], v.cost)
		}
	}
}
