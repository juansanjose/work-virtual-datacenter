package agents

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (g *GitHub) EnsureIssue(ctx context.Context, t Task) (string, error) {
	identity, err := g.Identity(ctx)
	if err != nil {
		return "", err
	}
	marker := "<!-- vdc-task:" + t.ID + ":" + t.Digest() + " -->"
	for page := 1; page <= 30; page++ {
		var issues []struct {
			Body string `json:"body"`
			URL  string `json:"html_url"`
		}
		route := fmt.Sprintf("%s/issues?state=all&creator=%s&per_page=100&page=%d", g.repoPath(), url.QueryEscape(identity), page)
		if err = g.call(ctx, "GET", route, nil, &issues); err != nil {
			return "", err
		}
		for _, issue := range issues {
			if strings.Contains(issue.Body, marker) {
				return issue.URL, nil
			}
		}
		if len(issues) < 100 {
			break
		}
		if page == 30 {
			return "", fmt.Errorf("issue inventory incomplete; refusing duplicate publication")
		}
	}
	body := t.Prompt + "\n\nOpenSpec `" + t.SpecChange + "` at `" + t.SpecRevision + "`\nTasks: " + strings.Join(t.SpecTasks, ", ") + "\n\nAcceptance:\n- " + strings.Join(t.Acceptance, "\n- ") + "\n\n" + marker
	var issue struct {
		URL string `json:"html_url"`
	}
	err = g.call(ctx, "POST", g.repoPath()+"/issues", map[string]string{"title": t.Title, "body": body}, &issue)
	return issue.URL, err
}

func RunGitHubServices(ctx context.Context, s *Store, cfg ExecutorConfig) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		if !cfg.EnableGitHub {
			observe(s, "github", "github", "disabled", "GitHub workflow not enabled", time.Now())
		} else {
			limited, cancel := context.WithTimeout(ctx, 25*time.Second)
			err := githubTick(limited, s, cfg)
			cancel()
			status, detail := "healthy", "publication and review reconciliation active"
			if err != nil {
				status = "blocked"
				detail = err.Error()
			}
			observe(s, "github", "github", status, detail, time.Now())
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func githubTick(ctx context.Context, s *Store, cfg ExecutorConfig) error {
	publisher, err := loadGitHub(cfg, false)
	if err != nil {
		return err
	}
	reviewer, err := loadGitHub(cfg, true)
	if err != nil {
		return err
	}
	pubIdentity, err := publisher.Identity(ctx)
	if err != nil {
		return err
	}
	reviewIdentity, err := reviewer.Identity(ctx)
	if err != nil {
		return err
	}
	if pubIdentity == reviewIdentity || pubIdentity != cfg.PublisherLogin || reviewIdentity != cfg.ReviewerLogin {
		return fmt.Errorf("independent configured GitHub identities are required")
	}
	var paused bool
	_ = s.Get("settings", "paused", &paused)
	if paused {
		return nil
	}
	return reconcileGitHubTasks(ctx, s, cfg, publisher, reviewer)
}

func reconcileGitHubTasks(ctx context.Context, s *Store, cfg ExecutorConfig, publisher, reviewer *GitHub) error {
	raw, err := s.List("tasks")
	if err != nil {
		return err
	}
	var failures []error
	for _, data := range raw {
		var t Task
		if err = json.Unmarshal(data, &t); err != nil {
			return err
		}
		stepErr := func() error {
			if t.Status == "proposed" || t.Status == "cancelled" || t.Status == "failed" || t.Status == "blocked" {
				return nil
			}
			if err = s.taskEffectCurrent(t); err != nil {
				return err
			}
			if t.IssueURL == "" {
				t.IssueURL, err = publisher.EnsureIssue(ctx, t)
				if err != nil {
					return err
				}
				if t, err = s.SetTaskLinks(t.ID, t.IssueURL, ""); err != nil {
					return err
				}
			}
			if t.Status == "completed" {
				if err = publisher.CompleteIssue(ctx, t); err != nil {
					return err
				}
				return nil
			}
			if t.Status != "review" {
				return nil
			}
			if t.PRURL == "" || t.Attempt > 1 {
				if err = s.taskEffectCurrent(t); err != nil {
					return err
				}
				repo, ok := cfg.Repositories[t.Repository]
				if !ok {
					return fmt.Errorf("task repository is not configured")
				}
				pr, err := publisher.Publish(ctx, t, repo, cfg.StateDir+"/worktrees/"+t.ID)
				if err != nil {
					return err
				}
				t.PRURL = pr.URL
				if t, err = s.SetTaskLinks(t.ID, "", t.PRURL); err != nil {
					return err
				}
			}
			parts := strings.Split(strings.TrimRight(t.PRURL, "/"), "/")
			number, err := strconv.Atoi(parts[len(parts)-1])
			if err != nil {
				return err
			}
			if t.Attempt > 1 {
				text, e := implementationReport(cfg, t)
				if e != nil {
					return e
				}
				if err = publisher.EnsureComment(ctx, number, "fix-"+t.RuntimeKey(), text); err != nil {
					return err
				}
			}
			var old PullRequest
			prs, err := s.List("prs")
			if err != nil {
				return err
			}
			for _, b := range prs {
				var p PullRequest
				if json.Unmarshal(b, &p) == nil && p.TaskID == t.ID {
					old = p
				}
			}
			p, err := publisher.Snapshot(ctx, number, t, old)
			if err != nil {
				return err
			}
			if err = s.Put(NewID(), "prs", p.ID, "github-reconciler", p); err != nil {
				return err
			}
			if p.State == "merged" {
				if err = s.Transition(t.ID, "completed", "", "github-reconciler"); err != nil {
					return err
				}
				return nil
			}
			if p.Checks != "passed" && p.Checks != "failed" {
				return nil
			}
			key := reviewKey(t.ID, p.HeadSHA)
			var result ReviewResult
			if err = s.Get("reviews", key, &result); err == ErrNotFound || (err == nil && result.InvalidReason != "") {
				if p.Rounds >= 3 {
					return s.Transition(t.ID, "blocked", "three unsuccessful review rounds; operator intervention required", "codex-supervisor")
				}
				if err = launchSupervisor(ctx, s, cfg, t, p); err != nil {
					return err
				}
				return nil
			} else if err != nil {
				return err
			}
			if result.HeadSHA != p.HeadSHA {
				return fmt.Errorf("review head mismatch")
			}
			if p.State == "draft" {
				if err = publisher.Ready(ctx, number); err != nil {
					return err
				}
				p.State = "open"
			}
			if p.ReviewedSHA != p.HeadSHA || p.ReviewID != result.ID {
				if err = s.taskEffectCurrent(t); err != nil {
					return err
				}
				if _, err = reviewer.SubmitReview(ctx, number, result); err != nil {
					return err
				}
				p.ReviewedSHA = p.HeadSHA
				p.ReviewID = result.ID
				p.LowRisk = result.LowRisk
				p.Rounds++
				if result.Verdict == "approve" {
					p.Review = "approved"
				} else {
					p.Review = "changes_requested"
				}
				if err = s.Put(NewID(), "prs", p.ID, "codex-supervisor", p); err != nil {
					return err
				}
			}
			if p.Review == "changes_requested" {
				message := Message{ID: result.ID + "-findings", Team: t.Team, TaskID: t.ID, Author: "codex-supervisor", Text: result.Summary, Created: time.Now().UTC()}
				for _, finding := range result.Findings {
					message.Text += fmt.Sprintf("\n%s:%d %s", finding.Path, finding.Line, finding.Body)
				}
				if _, err = s.Message(message); err != nil {
					return err
				}
				state := "changes_requested"
				if t.ReviewOnly {
					state = "blocked"
				}
				if err = s.Transition(t.ID, state, "Codex review findings recorded on GitHub", "codex-supervisor"); err != nil {
					return err
				}
				return nil
			}
			p, err = publisher.Snapshot(ctx, number, t, p)
			if err != nil {
				return err
			}
			if err = s.Put(NewID(), "prs", p.ID, "github-reconciler", p); err != nil {
				return err
			}
			if cfg.AutoMerge && p.Eligible {
				if err = s.taskEffectCurrent(t); err != nil {
					return err
				}
				if err = publisher.Merge(ctx, number, p); err != nil {
					return err
				}
			}
			return nil
		}()
		if stepErr != nil {
			failures = append(failures, fmt.Errorf("task %s: %w", t.ID, stepErr))
		}
	}
	return errors.Join(failures...)
}

func launchSupervisor(ctx context.Context, s *Store, cfg ExecutorConfig, t Task, p PullRequest) error {
	if err := s.taskEffectCurrent(t); err != nil {
		return err
	}
	if cfg.ReviewerRunner == "" {
		return fmt.Errorf("native Codex reviewer runner is not configured")
	}
	key := reviewKey(t.ID, p.HeadSHA)
	var current Agent
	retry := false
	var priorTerminal Terminal
	var priorStopped bool
	if e := s.Get("agents", key, &current); e == nil {
		if current.TerminalID == "" {
			return fmt.Errorf("review launch outcome unresolved; inspect before retry")
		}
		terminal, e := (Herdr{Binary: cfg.HerdrBinary}).Inspect(ctx, current.TerminalID)
		if e != nil {
			return e
		}
		if terminal.State == "live" && terminalHasDriver(terminal, "review", "--task", t.ID) {
			return s.touchRuntime(key, current.TerminalID)
		}
		stopped, e := reviewerStopped(ctx, cfg, current)
		if e != nil {
			return e
		}
		priorTerminal, priorStopped = terminal, stopped
		retry = true
	} else if e != ErrNotFound {
		return e
	}
	agents, err := s.List("agents")
	if err != nil {
		return err
	}
	for _, b := range agents {
		var a Agent
		if json.Unmarshal(b, &a) == nil && a.Team == "supervisor" && a.ID != "supervisor" && a.ID != key && (a.Status == "registered" || a.Status == "running" || a.Status == "working" || a.Status == "unresolved") {
			return nil
		}
	}
	if err = checkHeadroom(); err != nil {
		return err
	}
	agent := Agent{ID: key, ParentID: "supervisor", RootTask: t.ID, Team: "supervisor", Runtime: "codex", Model: "gpt-6.1-sol", Status: "registered", Machine: "r640", Heartbeat: time.Now().UTC()}
	if retry {
		current, err = s.prepareSupervisorRetry(current, p.HeadSHA, priorTerminal, priorStopped)
		if err != nil {
			return err
		}
		agent = current
	} else {
		agent.RuntimeAttempt = 1
		if err = s.Put("register:"+key, "agents", key, "scheduler", agent); err != nil {
			return err
		}
	}
	h := Herdr{Binary: cfg.HerdrBinary}
	name := reviewerTerminalName(key, agent.RuntimeAttempt)
	b, err := h.command(ctx, "run", "--json", "--bg", "--outlive-parent", "--no-notify", "--name", name, "--label", "herdr.space="+cfg.teamSpace("supervisor"), "--label", "herdr.tab="+t.ID, "--label", "vdc.agent="+key, "--label", "vdc.task="+t.ID, "--", cfg.ReviewerRunner, t.ID, p.HeadSHA)
	if err != nil {
		return err
	}
	var terminal Terminal
	if err = json.Unmarshal(b, &terminal); err != nil || terminal.ID == "" {
		return fmt.Errorf("review terminal identity unresolved")
	}
	return s.attachRuntime(key, terminal.ID)
}

func implementationReport(cfg ExecutorConfig, t Task) (string, error) {
	report, err := hermesResult(filepath.Join(cfg.StateDir, "artifacts", t.ID, fmt.Sprintf("attempt-%d", t.Attempt), "runtime.jsonl"))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Hermes/DeepSeek implementation attempt %d\n\n%s", t.Attempt, report), nil
}

func hermesResult(transcript string) (string, error) {
	file, err := os.Open(transcript)
	if err != nil {
		return "", err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 8<<20)
	report := ""
	for scanner.Scan() {
		e, err := DecodeRuntimeEvent("hermes", scanner.Bytes())
		if err != nil {
			return "", err
		}
		if e.Terminal && !e.Failed {
			report = e.Text
		}
	}
	if err = scanner.Err(); err != nil {
		return "", err
	}
	if report == "" {
		return "", fmt.Errorf("implementation result missing discussion evidence")
	}
	if len(report) > 48000 {
		report = report[:48000]
	}
	return report, nil
}
