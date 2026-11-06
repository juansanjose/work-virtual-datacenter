package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type executorPeerKey struct{}

type ExecutorConfig struct {
	Socket             string                `json:"socket"`
	StateDir           string                `json:"state_dir"`
	HerdrBinary        string                `json:"herdr_binary"`
	Runner             string                `json:"runner"`
	Image              string                `json:"image"`
	ProfileRoot        string                `json:"profile_root"`
	Repositories       map[string]string     `json:"repositories"`
	Pricing            map[string]TokenPrice `json:"pricing"`
	GitHubRepository   string                `json:"github_repository"`
	PublisherTokenFile string                `json:"publisher_token_file"`
	ReviewerTokenFile  string                `json:"reviewer_token_file"`
	PublisherLogin     string                `json:"publisher_login"`
	ReviewerLogin      string                `json:"reviewer_login"`
	CodexPackage       string                `json:"codex_package"`
	MCPBinary          string                `json:"mcp_binary"`
	CodexAuth          string                `json:"codex_auth"`
	ResearchRunner     string                `json:"research_runner"`
	ReviewerRunner     string                `json:"reviewer_runner"`
	EnableGitHub       bool                  `json:"enable_github"`
	HerdrSpaces        map[string]string     `json:"herdr_spaces"`
	AutoMerge          bool                  `json:"auto_merge"`
}

// ServeExecutor is a narrow privileged broker: fixed Herdr operations, not arbitrary commands.
// Its Unix socket must be writable only by the control service group.
func ServeExecutor(ctx context.Context, cfg ExecutorConfig) error {
	if cfg.Socket == "" || cfg.HerdrBinary == "" || cfg.Runner == "" {
		return fmt.Errorf("incomplete executor configuration")
	}
	if err := os.MkdirAll(filepath.Dir(cfg.Socket), 0750); err != nil {
		return err
	}
	if err := os.Chown(filepath.Dir(cfg.Socket), 0, executorGroup()); err != nil {
		return err
	}
	// Do not unlink a live broker's socket on a second start.
	if connection, err := net.DialTimeout("unix", cfg.Socket, time.Second); err == nil {
		connection.Close()
		return fmt.Errorf("executor already listening")
	}
	if err := os.Remove(cfg.Socket); err != nil && !os.IsNotExist(err) {
		return err
	}
	listener, err := net.Listen("unix", cfg.Socket)
	if err != nil {
		return err
	}
	defer listener.Close()
	defer os.Remove(cfg.Socket)
	if err = os.Chmod(cfg.Socket, 0660); err != nil {
		return err
	}
	if err = os.Chown(cfg.Socket, 0, executorGroup()); err != nil {
		return err
	}
	s, err := Open(filepath.Join(cfg.StateDir, "state", "agents.db"))
	if err != nil {
		return err
	}
	defer s.Close()
	servicesCtx, cancelServices := context.WithCancel(ctx)
	defer cancelServices()
	done := make(chan struct{})
	go func() { defer close(done); RunGitHubServices(servicesCtx, s, cfg) }()
	defer func() { cancelServices(); <-done }()
	account, err := user.Lookup("vdc-agents")
	if err != nil {
		return err
	}
	serviceUID, err := strconv.Atoi(account.Uid)
	if err != nil {
		return err
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/worker" {
			serveWorkerTool(ctx, s, cfg, w, r)
			return
		}
		if r.Method == "POST" && r.URL.Path == "/review" {
			serveReviewTool(ctx, s, cfg, w, r)
			return
		}
		if r.Method != "POST" || r.URL.Path != "/herdr" {
			http.Error(w, "not found", 404)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		var req struct {
			Args []string `json:"args"`
		}
		if err := decode(r, &req); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		uid, known := r.Context().Value(executorPeerKey{}).(uint32)
		if !known || (uid != 0 && uid != uint32(serviceUID)) {
			http.Error(w, "Herdr control requires the service or operator identity", 403)
			return
		}
		args, err := executorArgs(s, cfg, req.Args)
		if err != nil {
			http.Error(w, err.Error(), 403)
			return
		}
		commandCtx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		if args[0] == "kill" {
			if err := killTaskContainer(commandCtx, s, args[1]); err != nil {
				http.Error(w, err.Error(), 502)
				return
			}
		}
		cmd := exec.CommandContext(commandCtx, cfg.HerdrBinary, args...)
		cmd.Env = append(os.Environ(), "HOME=/root")
		b, err := cmd.CombinedOutput()
		if err != nil {
			http.Error(w, "Herdr operation failed: "+string(b), 502)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	})
	server := &http.Server{ConnContext: func(ctx context.Context, c net.Conn) context.Context {
		if uid, e := executorPeerUID(c); e == nil {
			return context.WithValue(ctx, executorPeerKey{}, uid)
		}
		return ctx
	}, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 50 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	err = server.Serve(listener)
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

func killTaskContainer(ctx context.Context, s *Store, terminal string) error {
	rows, err := s.List("tasks")
	if err != nil {
		return err
	}
	for _, b := range rows {
		var t Task
		if json.Unmarshal(b, &t) != nil || t.Status != "cancelled" {
			continue
		}
		var a Agent
		if s.Get("agents", t.AgentID, &a) != nil || a.TerminalID != terminal {
			continue
		}
		name := "vdc-task-" + t.RuntimeKey()
		inventory, err := exec.CommandContext(ctx, "docker", "ps", "--filter", "name=^/"+name+"$", "--format", "{{.Names}}").Output()
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(inventory)) == "" {
			return nil
		}
		if b, err := exec.CommandContext(ctx, "docker", "kill", name).CombinedOutput(); err != nil {
			return fmt.Errorf("stop task container: %w: %s", err, b)
		}
		return nil
	}
	return fmt.Errorf("cancelled task not found")
}

func executorArgs(s *Store, cfg ExecutorConfig, args []string) ([]string, error) {
	if len(args) == 3 && args[0] == "ls" && args[1] == "--all" && args[2] == "--json" {
		return args, nil
	}
	if len(args) == 3 && args[0] == "get" && args[1] == "--json" {
		target := args[2]
		if strings.HasPrefix(target, "vdc-") && ValidID(target) {
			return args, nil
		}
		rows, err := s.List("agents")
		if err != nil {
			return nil, err
		}
		for _, b := range rows {
			var a Agent
			if json.Unmarshal(b, &a) == nil && a.TerminalID == target && target != "" {
				return args, nil
			}
		}
		return nil, fmt.Errorf("terminal not owned by agent platform")
	}
	if len(args) == 2 && args[0] == "kill" {
		rows, err := s.List("tasks")
		if err != nil {
			return nil, err
		}
		for _, b := range rows {
			var t Task
			if json.Unmarshal(b, &t) != nil || t.Status != "cancelled" {
				continue
			}
			var a Agent
			if s.Get("agents", t.AgentID, &a) == nil && a.TerminalID == args[1] && args[1] != "" {
				return args, nil
			}
		}
		return nil, fmt.Errorf("kill requires cancelled platform task")
	}
	if len(args) < 4 || args[0] != "run" || args[len(args)-3] != "--" || args[len(args)-2] != cfg.Runner {
		return nil, fmt.Errorf("only the fixed task runner may be launched")
	}
	id := args[len(args)-1]
	if !ValidID(id) {
		return nil, fmt.Errorf("invalid task ID")
	}
	var t Task
	if err := s.Get("tasks", id, &t); err != nil {
		return nil, err
	}
	if t.Status != "dispatching" && t.Status != "running" {
		return nil, fmt.Errorf("task not admitted")
	}
	if t.ApprovalDigest != t.Digest() {
		return nil, fmt.Errorf("task scope not approved")
	}
	// Reconstruct all arguments from approved state; ignore caller-supplied flags.
	name := "vdc-" + t.RuntimeKey()
	return []string{"run", "--json", "--bg", "--outlive-parent", "--no-notify", "--name", name, "--label", "herdr.space=" + cfg.teamSpace(t.Team), "--label", "herdr.tab=" + t.ID, "--label", "vdc.agent=" + t.AgentID, "--label", "vdc.task=" + t.ID, "--", cfg.Runner, t.ID}, nil
}

func ExecutorClient(ctx context.Context, socket string, args []string, out io.Writer) error {
	data, err := json.Marshal(map[string]any{"args": args})
	if err != nil {
		return err
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	client := &http.Client{Transport: transport, Timeout: 50 * time.Second}
	defer transport.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, "POST", "http://executor/herdr", strings.NewReader(string(data)))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(response.Body, 8192))
		return fmt.Errorf("executor %d: %s", response.StatusCode, b)
	}
	_, err = io.Copy(out, io.LimitReader(response.Body, 8<<20))
	return err
}

func (cfg ExecutorConfig) teamSpace(team string) string {
	if id := cfg.HerdrSpaces[team]; id != "" {
		return id
	}
	return "vdc-" + team
}
