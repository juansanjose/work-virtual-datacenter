package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/juansanjose/virtual-datacenter/internal/agents"
	"go.temporal.io/sdk/client"
)

type agentServerConfig struct {
	Listen        string `json:"listen"`
	MonitorListen string `json:"monitor_listen"`
	StateDir      string `json:"state_dir"`
	Principals    []struct {
		Name      string `json:"name"`
		Role      string `json:"role"`
		AgentID   string `json:"agent_id"`
		TokenFile string `json:"token_file"`
	} `json:"principals"`
	Temporal       string `json:"temporal"`
	HerdrBinary    string `json:"herdr_binary"`
	Runner         string `json:"runner"`
	EnableDispatch bool   `json:"enable_dispatch"`
	RuntimeGate    string `json:"runtime_gate"`
	NATS           string `json:"nats"`
	Prometheus     string `json:"prometheus"`
}

func agentsCmd(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: vdc agents serve|mcp|status|request|rebuild --config FILE")
		return exitError
	}
	fs := flag.NewFlagSet("agents "+args[0], flag.ContinueOnError)
	config := fs.String("config", "/etc/vdc-agents/client.json", "configuration JSON")
	method := fs.String("method", "GET", "request method")
	path := fs.String("path", "/v1/status", "API path")
	file := fs.String("file", "", "request body file (- for stdin)")
	childID := fs.String("child", "", "registered research child ID")
	taskID := fs.String("task", "", "approved task ID")
	socket := fs.String("socket", "/run/vdc-agent-executor/herdr.sock", "executor socket")
	team := fs.String("team", "", "team filter for view")
	head := fs.String("head", "", "exact PR head SHA for review")
	prNumber := fs.Int("number", 0, "existing PR number for operator review adoption")
	contextFile := fs.String("context", "", "scoped review MCP context file")
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	var err error
	switch args[0] {
	case "worker-mcp":
		err = agents.ServeWorkerMCP(ctx, *contextFile, os.Stdin, os.Stdout)
	case "review-mcp":
		err = agents.ServeReviewMCP(ctx, *contextFile, os.Stdin, os.Stdout)
	case "executor", "execute", "review", "reconcile-runtime", "retry-review", "retry-check", "research", "adopt-review", "reconcile-research":
		var cfg agents.ExecutorConfig
		var b []byte
		b, err = os.ReadFile(*config)
		if err != nil {
			break
		}
		if err = json.Unmarshal(b, &cfg); err != nil {
			break
		}
		if args[0] == "adopt-review" {
			var intent agents.Task
			b, err = os.ReadFile(*file)
			if err == nil {
				err = json.Unmarshal(b, &intent)
			}
			if err == nil {
				err = agents.ImportReview(ctx, cfg, intent, *prNumber, *head)
			}
		} else if args[0] == "reconcile-research" {
			err = agents.ReconcileResearch(ctx, cfg, *childID)
		} else if args[0] == "research" {
			err = agents.ExecuteResearch(ctx, cfg, *childID)
		} else if args[0] == "retry-check" {
			err = agents.AuthorizeCheckRetry(cfg, *taskID, *head)
		} else if args[0] == "retry-review" {
			err = agents.RetryToolingReview(ctx, cfg, *taskID, *head)
		} else if args[0] == "reconcile-runtime" {
			err = agents.ReconcileRuntime(ctx, cfg, *taskID)
		} else if args[0] == "executor" {
			err = agents.ServeExecutor(ctx, cfg)
		} else if args[0] == "review" {
			err = agents.ReviewTask(ctx, cfg, *taskID, *head)
		} else {
			err = agents.ExecuteBounded(ctx, cfg, *taskID)
		}
	case "hc-client":
		err = agents.ExecutorClient(ctx, *socket, fs.Args(), os.Stdout)
	case "serve", "rebuild":
		var cfg agentServerConfig
		var b []byte
		b, err = os.ReadFile(*config)
		if err == nil {
			err = json.Unmarshal(b, &cfg)
		}
		if err != nil {
			break
		}
		if cfg.StateDir == "" {
			err = fmt.Errorf("state_dir required")
			break
		}
		var store *agents.Store
		store, err = agents.Open(filepath.Join(cfg.StateDir, "agents.db"))
		if err != nil {
			break
		}
		defer store.Close()
		if args[0] == "rebuild" {
			err = store.Rebuild(ctx)
			break
		}
		api := &agents.API{Store: store}
		for _, p := range cfg.Principals {
			var token []byte
			token, err = os.ReadFile(p.TokenFile)
			if err != nil {
				break
			}
			if p.Role != "read" && p.Role != "coordinator" && p.Role != "operator" && p.Role != "worker" {
				err = fmt.Errorf("invalid principal role")
				break
			}
			api.Principals = append(api.Principals, agents.Principal{Name: p.Name, Role: p.Role, AgentID: p.AgentID, Token: strings.TrimSpace(string(token))})
		}
		if err != nil {
			break
		}
		if len(api.Principals) == 0 {
			err = fmt.Errorf("at least one authenticated principal required")
			break
		}
		var tc client.Client
		if cfg.Temporal != "" {
			tc, err = client.Dial(client.Options{HostPort: cfg.Temporal})
			if err != nil {
				break
			}
			defer tc.Close()
			var tw interface{ Stop() }
			tw, err = agents.StartTemporalWorker(tc, &agents.Activities{Store: store, Herdr: agents.Herdr{Binary: cfg.HerdrBinary, Runner: cfg.Runner}})
			if err != nil {
				break
			}
			defer tw.Stop()
		}
		if cfg.EnableDispatch && tc == nil {
			err = fmt.Errorf("dispatch requires Temporal")
			break
		}
		servicesCtx, cancelServices := context.WithCancel(ctx)
		defer cancelServices()
		scheduler := &agents.Scheduler{Store: store, Temporal: tc, Herdr: agents.Herdr{Binary: cfg.HerdrBinary, Runner: cfg.Runner}, Enabled: cfg.EnableDispatch, GateFile: cfg.RuntimeGate}
		servicesDone := make(chan struct{})
		go func() {
			defer close(servicesDone)
			agents.RunServices(servicesCtx, store, scheduler, cfg.NATS, cfg.Prometheus)
		}()
		defer func() { cancelServices(); <-servicesDone }()
		if cfg.Listen == "" {
			cfg.Listen = "127.0.0.1:8740"
		}
		server := &http.Server{Addr: cfg.Listen, Handler: api, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
		if cfg.MonitorListen != "" {
			monitor := &http.Server{Addr: cfg.MonitorListen, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" {
					http.Error(w, "read-only monitoring listener", 403)
					return
				}
				api.ServeHTTP(w, r)
			}), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
			go func() {
				if e := monitor.ListenAndServe(); e != nil && e != http.ErrServerClosed {
					fmt.Fprintln(os.Stderr, "monitoring listener:", e)
					stop()
				}
			}()
			defer monitor.Close()
		}
		go func() {
			<-ctx.Done()
			shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = server.Shutdown(shutdown)
		}()
		fmt.Fprintln(os.Stderr, "agent control API:", cfg.Listen)
		err = server.ListenAndServe()
		if err == http.ErrServerClosed {
			err = nil
		}
	case "mcp", "status", "request", "view":
		var client *agents.Client
		client, err = agents.LoadClient(*config)
		if err != nil {
			break
		}
		if args[0] == "view" {
			err = agents.WatchFleet(ctx, client, *team, os.Stdout)
			break
		}
		if args[0] == "mcp" {
			err = agents.ServeMCP(ctx, client, os.Stdin, os.Stdout)
			break
		}
		if args[0] == "status" {
			*method = "GET"
			*path = "/v1/status"
		}
		var body []byte
		if *file == "-" {
			body, err = io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		} else if *file != "" {
			body, err = os.ReadFile(*file)
		}
		if err != nil {
			break
		}
		var result json.RawMessage
		result, err = client.Request(ctx, *method, *path, body)
		if err == nil {
			fmt.Fprintln(os.Stdout, string(result))
		}
	default:
		err = fmt.Errorf("unknown agents command %q", args[0])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitError
	}
	return exitOK
}
