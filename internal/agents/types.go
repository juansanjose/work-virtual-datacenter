// Package agents implements the durable engineering-team control plane.
package agents

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
)

var Teams = []string{"virtualization", "compute", "kubernetes", "slurm", "networking", "baremetal", "monitoring", "go"}
var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$`)
var commitID = regexp.MustCompile(`^[a-f0-9]{40}$`)

func ValidID(id string) bool { return identifier.MatchString(id) }
func ValidTeam(team string) bool {
	for _, t := range Teams {
		if team == t {
			return true
		}
	}
	return team == "supervisor" || team == "coordinator"
}

type Agent struct {
	RuntimeLaunched bool      `json:"runtime_launched,omitempty"`
	RuntimeAttempt  int       `json:"runtime_attempt,omitempty"`
	ID              string    `json:"id"`
	ParentID        string    `json:"parent_id,omitempty"`
	RootTask        string    `json:"root_task,omitempty"`
	Team            string    `json:"team"`
	Runtime         string    `json:"runtime"`
	Model           string    `json:"model"`
	Status          string    `json:"status"`
	Activity        string    `json:"activity,omitempty"`
	SessionID       string    `json:"session_id,omitempty"`
	TerminalID      string    `json:"terminal_id,omitempty"`
	Machine         string    `json:"machine"`
	Owner           string    `json:"owner,omitempty"`
	Heartbeat       time.Time `json:"heartbeat"`
	Stale           bool      `json:"stale"`
}

type Task struct {
	ID             string    `json:"id"`
	Team           string    `json:"team"`
	Title          string    `json:"title"`
	Prompt         string    `json:"prompt"`
	Repository     string    `json:"repository"`
	BaseCommit     string    `json:"base_commit"`
	BaseBranch     string    `json:"base_branch,omitempty"`
	SpecChange     string    `json:"spec_change"`
	SpecRevision   string    `json:"spec_revision"`
	SpecTasks      []string  `json:"spec_tasks"`
	Acceptance     []string  `json:"acceptance"`
	AllowedPaths   []string  `json:"allowed_paths"`
	Dependencies   []string  `json:"dependencies"`
	EstimateUSD    float64   `json:"estimate_usd"`
	AllowResearch  bool      `json:"allow_research,omitempty"`
	ReviewOnly     bool      `json:"review_only,omitempty"`
	Status         string    `json:"status"`
	ApprovalDigest string    `json:"approval_digest,omitempty"`
	AgentID        string    `json:"agent_id,omitempty"`
	Attempt        int       `json:"attempt"`
	WorkflowID     string    `json:"workflow_id,omitempty"`
	IssueURL       string    `json:"issue_url,omitempty"`
	PRURL          string    `json:"pr_url,omitempty"`
	Error          string    `json:"error,omitempty"`
	Created        time.Time `json:"created"`
	Updated        time.Time `json:"updated"`
}

// Digest excludes execution fields: approval binds intent, scope and price allowance.
func (t Task) Digest() string {
	if t.BaseBranch == "" {
		t.BaseBranch = "main"
	}
	t.Status = ""
	t.ApprovalDigest = ""
	t.AgentID = ""
	t.Attempt = 0
	t.WorkflowID = ""
	t.IssueURL = ""
	t.PRURL = ""
	t.Error = ""
	t.Created = time.Time{}
	t.Updated = time.Time{}
	b, _ := json.Marshal(t)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (t Task) Validate() error {
	if !ValidID(t.ID) || len(t.ID) > 64 || !ValidTeam(t.Team) || t.Team == "supervisor" || t.Team == "coordinator" {
		return fmt.Errorf("invalid task ID or engineering team")
	}
	if t.Title == "" || t.Prompt == "" || t.Repository == "" || t.BaseCommit == "" || t.SpecChange == "" || t.SpecRevision == "" || len(t.SpecTasks) == 0 || len(t.Acceptance) == 0 || len(t.AllowedPaths) == 0 {
		return fmt.Errorf("task requires title, prompt, repository, base/spec revisions, spec tasks, acceptance and allowed paths")
	}
	if !commitID.MatchString(t.BaseCommit) || !commitID.MatchString(t.SpecRevision) || !ValidID(t.SpecChange) {
		return fmt.Errorf("base/spec revisions must be full immutable commit SHAs and change name must be an identifier")
	}
	for _, scope := range t.AllowedPaths {
		clean := strings.TrimSuffix(scope, "/")
		if clean == "" || path.Clean(clean) != clean || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "../") || clean == ".." || clean == ".git" || strings.HasPrefix(clean, ".git/") {
			return fmt.Errorf("invalid allowed path %q", scope)
		}
	}
	if t.EstimateUSD <= 0 || t.EstimateUSD > 3 {
		return fmt.Errorf("implementation allowance must be greater than zero and at most $3")
	}
	for _, d := range t.Dependencies {
		if !ValidID(d) || d == t.ID {
			return fmt.Errorf("invalid dependency")
		}
	}
	return nil
}

type Message struct {
	ID      string    `json:"id"`
	Team    string    `json:"team"`
	TaskID  string    `json:"task_id,omitempty"`
	Author  string    `json:"author"`
	Text    string    `json:"text"`
	Created time.Time `json:"created"`
}

// Usage is one cumulative runtime-session report, never a parent aggregate.
type Usage struct {
	ID        string    `json:"id"`
	AgentID   string    `json:"agent_id"`
	SessionID string    `json:"session_id"`
	Team      string    `json:"team"`
	Model     string    `json:"model"`
	Billing   string    `json:"billing"` // metered or account
	Input     int64     `json:"input_tokens"`
	Output    int64     `json:"output_tokens"`
	CacheRead int64     `json:"cache_read_tokens"`
	CostUSD   *float64  `json:"cost_usd"`
	CostKind  string    `json:"cost_kind"` // actual, estimated, unavailable
	Day       string    `json:"day"`
	Observed  time.Time `json:"observed"`
}

type PullRequest struct {
	ID          string    `json:"id"`
	TaskID      string    `json:"task_id"`
	URL         string    `json:"url"`
	HeadSHA     string    `json:"head_sha"`
	BaseSHA     string    `json:"base_sha,omitempty"`
	ReviewedSHA string    `json:"reviewed_sha,omitempty"`
	ReviewID    string    `json:"review_id,omitempty"`
	State       string    `json:"state"`
	Checks      string    `json:"checks"`
	Review      string    `json:"review"`
	Rounds      int       `json:"rounds"`
	Eligible    bool      `json:"eligible"`
	LowRisk     bool      `json:"low_risk"`
	Reason      string    `json:"reason,omitempty"`
	Observed    time.Time `json:"observed"`
}

type Observation struct {
	ID       string    `json:"id"`
	Source   string    `json:"source"`
	Status   string    `json:"status"`
	Detail   string    `json:"detail"`
	Observed time.Time `json:"observed"`
	Stale    bool      `json:"stale"`
}

type Event struct {
	Sequence int64           `json:"sequence"`
	ID       string          `json:"id"`
	Kind     string          `json:"kind"`
	EntityID string          `json:"entity_id"`
	Actor    string          `json:"actor"`
	Data     json.RawMessage `json:"data"`
	Created  time.Time       `json:"created"`
}

type Budget struct {
	Categories      map[string]BudgetCategory `json:"categories"`
	Day             string                    `json:"day"`
	LimitUSD        float64                   `json:"limit_usd"`
	SpentUSD        float64                   `json:"spent_usd"`
	ReservedUSD     float64                   `json:"reserved_usd"`
	RemainingUSD    float64                   `json:"remaining_usd"`
	UnknownSessions int                       `json:"unknown_sessions"`
	AccountTokens   int64                     `json:"account_tokens"`
}

type BudgetCategory struct {
	LimitUSD     float64 `json:"limit_usd"`
	SpentUSD     float64 `json:"spent_usd"`
	ReservedUSD  float64 `json:"reserved_usd"`
	RemainingUSD float64 `json:"remaining_usd"`
}

func usageCategory(model, team string) string {
	if model == researchModel {
		return "research"
	}
	if team == "supervisor" {
		return "review"
	}
	return "implementation"
}

func (t Task) RuntimeKey() string { return fmt.Sprintf("%s-%d", t.Digest()[:20], t.Attempt) }
func usageKey(agent, session string) string {
	sum := sha256.Sum256([]byte(agent + "\x00" + session))
	return fmt.Sprintf("usage-%x", sum[:16])
}
