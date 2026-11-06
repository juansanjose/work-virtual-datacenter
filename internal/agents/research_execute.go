package agents

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

func ExecuteResearch(ctx context.Context, cfg ExecutorConfig, id string) (resultErr error) {
	if !ValidID(id) || !strings.Contains(cfg.Image, "@sha256:") {
		return fmt.Errorf("registered child and pinned image required")
	}
	if cfg.Pricing[researchModel].Input <= 0 || cfg.Pricing[researchModel].Output <= 0 {
		return fmt.Errorf("validated research prices required before inference")
	}
	ProgramStatus(os.Stdout, "working", "vdc-research")
	defer func() {
		state := "done"
		if resultErr != nil {
			state = "error"
		}
		ProgramStatus(os.Stdout, state, "vdc-research")
	}()
	s, err := Open(filepath.Join(cfg.StateDir, "state", "agents.db"))
	if err != nil {
		return err
	}
	defer s.Close()
	var job ResearchJob
	if err = s.Get("delegations", id, &job); err != nil {
		return err
	}
	if job.Status == "completed" {
		fmt.Println("Previously verified research result; no new inference:", job.Result)
		return nil
	}
	var task Task
	if err = s.Get("tasks", job.TaskID, &task); err != nil {
		return err
	}
	if task.Status != "running" || !task.AllowResearch || task.AgentID != job.ParentID || task.Digest() != job.Digest || task.ApprovalDigest != job.Digest {
		return fmt.Errorf("child scope is no longer admitted")
	}
	var agent Agent
	if err = s.Get("agents", id, &agent); err != nil {
		return err
	}
	if agent.ParentID != task.AgentID || agent.RootTask != task.ID || agent.Runtime != "hermes" || agent.Model != researchModel {
		return fmt.Errorf("registered child identity mismatch")
	}
	defer func() {
		if resultErr != nil {
			cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
			defer stop()
			terminated, _ := researchTermination(cleanup, cfg, job, true)
			if terminated {
				profile := filepath.Join(cfg.StateDir, "research", id, "profile")
				if _, e := observeHermesUsage(s, profile, task, agent, cfg.Pricing[researchModel], job.Created.Add(-time.Second)); e != nil {
					terminated = false
				}
			}
			_ = s.researchFailure(id, resultErr.Error(), terminated)
		}
	}()
	base := filepath.Join(cfg.StateDir, "research", id)
	profile := filepath.Join(base, "profile")
	packet := filepath.Join(base, "packet")
	for _, dir := range []string{base, profile, packet} {
		if err = os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	if _, err = os.Stat(filepath.Join(profile, "auth.json")); os.IsNotExist(err) {
		source := filepath.Join(cfg.StateDir, "runtime-profiles", task.ID, fmt.Sprintf("attempt-%d", task.Attempt), "auth.json")
		auth, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(profile, "auth.json"), auth, 0600); err != nil {
			return err
		}
		settings := map[string]any{"_config_version": 52, "model": map[string]any{"provider": "nous", "default": researchModel}, "agent": map[string]any{"max_turns": 15, "run_budget_seconds": 180}, "plugins": map[string]any{"enabled": []string{}}, "skills": map[string]any{"external_dirs": []string{}}}
		data, err := yaml.Marshal(settings)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(profile, "config.yaml"), data, 0600); err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(profile, "SOUL.md"), []byte("You are a read-only source investigator. Analyze only the supplied question and captured source. Never execute code, edit source, read credentials, delegate, merge or deploy. Return concise evidence with file/line references."), 0444); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(packet, "prompt.txt"), []byte(job.Prompt), 0444); err != nil {
		return err
	}
	if err = os.Chmod(packet, 0755); err != nil {
		return err
	}
	if err = filepath.WalkDir(profile, func(p string, _ os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		return os.Lchown(p, 10000, 10000)
	}); err != nil {
		return err
	}
	limited, cancel := context.WithTimeout(ctx, 200*time.Second)
	defer cancel()
	name := "vdc-" + id
	defer func() {
		if limited.Err() != nil {
			cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
			defer stop()
			_ = exec.CommandContext(cleanup, "docker", "kill", name).Run()
		}
	}()
	state, inspectErr := exec.CommandContext(limited, "docker", "inspect", "--format", "{{.State.Status}}", name).Output()
	var cmd *exec.Cmd
	if inspectErr == nil {
		if strings.TrimSpace(string(state)) != "running" && strings.TrimSpace(string(state)) != "exited" {
			return fmt.Errorf("child container state unresolved")
		}
		cmd = exec.CommandContext(limited, "docker", "logs", "--follow", name)
	} else {
		inventory, e := exec.CommandContext(limited, "docker", "ps", "--all", "--filter", "name=^/"+name+"$", "--format", "{{.Names}}").Output()
		if e != nil {
			return e
		}
		if strings.TrimSpace(string(inventory)) != "" {
			return fmt.Errorf("existing child needs reconciliation")
		}
		// No parent checkout, shell, file tools, MCP sockets or privileged credentials
		// are mounted. The model sees only its captured source prompt and own Nous auth.
		args := []string{"run", "--network", "vdc-agents", "--init", "--name", name, "--label", "vdc.task=" + task.ID, "--label", "vdc.child=" + id, "--user", "10000:10000", "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--memory", "2g", "--cpus", "1", "--pids-limit", "128", "--cgroup-parent", "vdc-agents.slice", "--tmpfs", "/tmp:rw,nosuid,nodev,size=256m", "--workdir", "/opt/data", "--mount", "type=bind,src=" + profile + ",dst=/opt/data", "--mount", "type=bind,src=" + packet + ",dst=/packet,readonly", "--env", "HOME=/opt/data", "--env", "HERMES_HOME=/opt/data", "--entrypoint", "/usr/bin/timeout", cfg.Image, "--signal=TERM", "--kill-after=10s", "180", "/opt/hermes/bin/hermes", "chat", "--query-file", "/packet/prompt.txt", "--oneshot", "--format", "stream-json", "--provider", "nous", "--model", researchModel, "--toolsets", "todo", "--max-turns", "15"}
		cmd = exec.CommandContext(limited, "docker", args...)
	}
	agent.Status = "running"
	agent.TerminalID = os.Getenv("HC_TERMINAL_ID")
	agent.Heartbeat = time.Now().UTC()
	if err = s.Put(NewID(), "agents", id, "research-executor", agent); err != nil {
		return err
	}
	job.Status = "running"
	job.TerminalID = agent.TerminalID
	job.Updated = time.Now().UTC()
	if err = s.Put(NewID(), "delegations", id, "research-executor", job); err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		return err
	}
	watchCtx, stopWatch := context.WithCancel(limited)
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchHermesUsage(watchCtx, s, profile, task, agent, cfg.Pricing[researchModel], time.Now().Add(-2*time.Second), func() {
			cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
			defer stop()
			_ = exec.CommandContext(cleanup, "docker", "kill", name).Run()
		})
	}()
	defer func() { stopWatch(); <-done }()
	transcript := filepath.Join(base, "runtime.jsonl")
	streamErr := FollowRuntimePriced(s, agent, io.TeeReader(stdout, os.Stdout), transcript, cfg.Pricing[researchModel])
	waitErr := cmd.Wait()
	if streamErr != nil {
		return streamErr
	}
	if waitErr != nil {
		return waitErr
	}
	code, err := exec.CommandContext(limited, "docker", "inspect", "--format", "{{.State.ExitCode}}", name).Output()
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(code)) != "0" {
		return fmt.Errorf("child container did not exit normally")
	}
	report, err := hermesResult(transcript)
	if err != nil {
		return err
	}
	if len(report) > 16000 {
		report = report[:16000]
	}
	if err = s.Get("delegations", id, &job); err != nil {
		return err
	}
	job.Status = "completed"
	job.Result = report
	job.Error = ""
	job.Updated = time.Now().UTC()
	return s.Put(NewID(), "delegations", id, "research-executor", job)
}
