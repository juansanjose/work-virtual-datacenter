package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

type GitHub struct {
	ReviewerLogin              string
	BaseURL, Repository, Token string
	HTTP                       *http.Client
	RequiredChecks             []string
}

func (g *GitHub) call(ctx context.Context, method, route string, body, out any) error {
	if g.Repository == "" || strings.Count(g.Repository, "/") != 1 {
		return fmt.Errorf("invalid GitHub repository")
	}
	var b []byte
	var err error
	if body != nil {
		b, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	base := g.BaseURL
	if base == "" {
		base = "https://api.github.com"
	}
	r, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+route, bytes.NewReader(b))
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+g.Token)
	r.Header.Set("Accept", "application/vnd.github+json")
	r.Header.Set("X-GitHub-Api-Version", "2026-03-10")
	r.Header.Set("Content-Type", "application/json")
	h := g.HTTP
	if h == nil {
		h = &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	res, err := h.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return fmt.Errorf("GitHub %s %s: HTTP %d: %s", method, route, res.StatusCode, data)
	}
	if out == nil {
		_, err = io.Copy(io.Discard, res.Body)
		return err
	}
	return json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out)
}
func (g *GitHub) repoPath() string { return "/repos/" + g.Repository }
func (g *GitHub) Identity(ctx context.Context) (string, error) {
	var user struct {
		Login string `json:"login"`
	}
	err := g.call(ctx, "GET", "/user", nil, &user)
	if err == nil && user.Login == "" {
		return "", fmt.Errorf("GitHub returned no authenticated identity")
	}
	return user.Login, err
}

type GitHubPR struct {
	Number       int    `json:"number"`
	URL          string `json:"html_url"`
	State        string `json:"state"`
	Draft        bool   `json:"draft"`
	NodeID       string `json:"node_id"`
	Merged       bool   `json:"merged"`
	ChangedFiles int    `json:"changed_files"`
	User         struct {
		Login string `json:"login"`
	} `json:"user"`
	Head struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
	} `json:"head"`
	Base struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
	} `json:"base"`
}
type GitHubFile struct {
	Filename string `json:"filename"`
	Previous string `json:"previous_filename"`
	Status   string `json:"status"`
}

func (g *GitHub) PR(ctx context.Context, number int) (GitHubPR, error) {
	var p GitHubPR
	if number <= 0 {
		return p, fmt.Errorf("invalid PR number")
	}
	err := g.call(ctx, "GET", g.repoPath()+"/pulls/"+strconv.Itoa(number), nil, &p)
	return p, err
}

func (g *GitHub) PRFiles(ctx context.Context, p GitHubPR) ([]GitHubFile, error) {
	all := []GitHubFile{}
	for page := 1; page <= 30; page++ {
		var files []GitHubFile
		route := fmt.Sprintf("%s/pulls/%d/files?per_page=100&page=%d", g.repoPath(), p.Number, page)
		if err := g.call(ctx, "GET", route, nil, &files); err != nil {
			return nil, err
		}
		all = append(all, files...)
		if len(files) < 100 {
			break
		}
	}
	if len(all) != p.ChangedFiles {
		return nil, fmt.Errorf("PR file list incomplete: got %d, expected %d", len(all), p.ChangedFiles)
	}
	return all, nil
}

func (g *GitHub) Checks(ctx context.Context, sha string) (string, error) {
	var status struct {
		State string `json:"state"`
		Count int    `json:"total_count"`
	}
	if err := g.call(ctx, "GET", g.repoPath()+"/commits/"+sha+"/status", nil, &status); err != nil {
		return "unknown", err
	}
	var checks struct {
		Total int `json:"total_count"`
		Runs  []struct {
			Name       string  `json:"name"`
			Status     string  `json:"status"`
			Conclusion *string `json:"conclusion"`
		} `json:"check_runs"`
	}
	if err := g.call(ctx, "GET", g.repoPath()+"/commits/"+sha+"/check-runs?per_page=100", nil, &checks); err != nil {
		return "unknown", err
	}
	if checks.Total != len(checks.Runs) {
		return "unknown", fmt.Errorf("check list truncated")
	}
	if status.State == "failure" || status.State == "error" {
		return "failed", nil
	}
	pending := status.Count > 0 && status.State != "success"
	for _, run := range checks.Runs {
		if run.Status != "completed" || run.Conclusion == nil {
			pending = true
			continue
		}
		switch *run.Conclusion {
		case "success":
		case "neutral", "skipped":
			pending = true
		default:
			return "failed", nil
		}
	}
	required := g.RequiredChecks
	if len(required) == 0 {
		required = []string{"Go tests"}
	}
	for _, name := range required {
		found := false
		for _, run := range checks.Runs {
			if run.Name == name {
				found = true
			}
		}
		if !found {
			return "missing", nil
		}
	}
	if status.Count == 0 && checks.Total == 0 {
		return "missing", nil
	}
	if pending {
		return "pending", nil
	}
	return "passed", nil
}

// AutoMergeScope is deliberately conservative; supervisor semantic classification is also required.
func AutoMergeScope(files []GitHubFile, allowed []string) (bool, string) {
	if len(files) == 0 {
		return false, "no changed files"
	}
	for _, f := range files {
		for _, name := range []string{f.Filename, f.Previous} {
			if name == "" {
				continue
			}
			clean := path.Clean(name)
			if clean != name || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "../") {
				return false, "unsafe file path"
			}
			permitted := false
			for _, prefix := range allowed {
				if name == prefix || strings.HasSuffix(prefix, "/") && strings.HasPrefix(name, prefix) {
					permitted = true
				}
			}
			if !permitted {
				return false, "change exceeds approved paths: " + name
			}
			for _, prefix := range []string{".github/", ".codex/", ".agents/", ".hermes/", "openspec/", "platform/", "network/", "inventory/", "changes/", "internal/agents/", "internal/deploy/", "internal/devices/", "internal/hostlifecycle/", "internal/redfish/", "internal/lease/", "internal/temporalwf/", "internal/workflow/", "internal/capacity/", "cmd/", "bin/install-", "bin/deploy", "go.mod", "go.sum", "versions.yaml", "Makefile"} {
				if strings.HasPrefix(name, prefix) {
					return false, "protected path: " + name
				}
			}
			lower := strings.ToLower(name)
			for _, word := range []string{"credential", "permission", "secret", "kubeconfig", ".env", "agents.md"} {
				if strings.Contains(lower, word) {
					return false, "protected security/instruction path: " + name
				}
			}
		}
	}
	return true, "scope permits automatic merge after independent review and checks"
}

func (g *GitHub) Snapshot(ctx context.Context, number int, task Task, old PullRequest) (PullRequest, error) {
	p, err := g.PR(ctx, number)
	if err != nil {
		return PullRequest{}, err
	}
	files, err := g.PRFiles(ctx, p)
	if err != nil {
		return PullRequest{}, err
	}
	checks, err := g.Checks(ctx, p.Head.SHA)
	if err != nil {
		return PullRequest{}, err
	}
	state := p.State
	if p.Draft {
		state = "draft"
	}
	if p.Merged {
		state = "merged"
	}
	key := sha256.Sum256([]byte(g.Repository + "#" + strconv.Itoa(number)))
	result := PullRequest{ID: fmt.Sprintf("pr-%x", key[:12]), TaskID: task.ID, URL: p.URL, HeadSHA: p.Head.SHA, State: state, Checks: checks, Review: "pending", Rounds: old.Rounds, Observed: time.Now().UTC()}
	if old.HeadSHA == p.Head.SHA {
		result.ReviewedSHA = old.ReviewedSHA
		result.ReviewID = old.ReviewID
		result.Review = old.Review
		result.LowRisk = old.LowRisk
	}
	result.BaseSHA = p.Base.SHA
	scope, reason := AutoMergeScope(files, task.AllowedPaths)
	result.Reason = reason
	result.Eligible = scope && result.LowRisk && checks == "passed" && result.Review == "approved" && result.ReviewedSHA == p.Head.SHA && state == "open" && p.Base.Ref == "main" && p.Base.SHA == task.BaseCommit
	if p.Base.SHA != task.BaseCommit {
		result.Reason = "base changed since the approved task; fresh scope approval is required"
	}
	if task.ReviewOnly {
		result.Eligible = false
		result.Reason = "imported candidate requires operator integration"
	}
	latest, err := g.PR(ctx, number)
	if err != nil {
		return PullRequest{}, err
	}
	if latest.Head.SHA != p.Head.SHA {
		return PullRequest{}, fmt.Errorf("%w: PR head changed during observation", ErrConflict)
	}
	return result, nil
}

type ReviewFinding struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Body string `json:"body"`
}
type ReviewResult struct {
	ID            string          `json:"id"`
	InvalidReason string          `json:"invalid_reason,omitempty"`
	HeadSHA       string          `json:"head_sha"`
	Verdict       string          `json:"verdict"`
	Summary       string          `json:"summary"`
	Tests         []string        `json:"tests"`
	Findings      []ReviewFinding `json:"findings"`
	LowRisk       bool            `json:"low_risk"`
}

func (g *GitHub) SubmitReview(ctx context.Context, number int, result ReviewResult) (string, error) {
	p, err := g.PR(ctx, number)
	if err != nil {
		return "", err
	}
	if p.Head.SHA != result.HeadSHA {
		return "", fmt.Errorf("%w: refusing review of stale head", ErrConflict)
	}
	identity, err := g.Identity(ctx)
	if err != nil {
		return "", err
	}
	if identity == p.User.Login {
		return "", fmt.Errorf("independent reviewer identity required")
	}
	if !ValidID(result.ID) || result.InvalidReason != "" {
		return "", fmt.Errorf("stable review ID required")
	}
	marker := "<!-- vdc-review:" + result.ID + " -->"
	var prior []struct {
		State string `json:"state"`
		Body  string `json:"body"`
		URL   string `json:"html_url"`
		User  struct {
			Login string `json:"login"`
		} `json:"user"`
	}
	if err = g.call(ctx, "GET", fmt.Sprintf("%s/pulls/%d/reviews?per_page=100", g.repoPath(), number), nil, &prior); err != nil {
		return "", err
	}
	if len(prior) >= 100 {
		return "", fmt.Errorf("review history requires pagination before publication")
	}
	for _, review := range prior {
		if review.State != "DISMISSED" && review.User.Login == identity && strings.Contains(review.Body, marker) {
			return review.URL, nil
		}
	}
	event := "REQUEST_CHANGES"
	if result.Verdict == "approve" && len(result.Findings) == 0 && len(result.Tests) > 0 {
		event = "APPROVE"
	} else if result.Verdict != "changes_requested" {
		return "", fmt.Errorf("review verdict lacks evidence")
	}
	comments := []map[string]any{}
	for _, f := range result.Findings {
		if f.Line < 1 || f.Path == "" || f.Body == "" {
			return "", fmt.Errorf("invalid review finding")
		}
		comments = append(comments, map[string]any{"path": f.Path, "line": f.Line, "side": "RIGHT", "body": f.Body})
	}
	body := result.Summary + "\n\nValidation:\n- " + strings.Join(result.Tests, "\n- ") + "\n\n" + marker
	var review struct {
		URL string `json:"html_url"`
	}
	err = g.call(ctx, "POST", fmt.Sprintf("%s/pulls/%d/reviews", g.repoPath(), number), map[string]any{"commit_id": result.HeadSHA, "body": body, "event": event, "comments": comments}, &review)
	return review.URL, err
}

func (g *GitHub) Merge(ctx context.Context, number int, p PullRequest) error {
	if !p.Eligible || p.HeadSHA == "" || p.ReviewedSHA != p.HeadSHA || !commitID.MatchString(p.BaseSHA) || g.ReviewerLogin == "" {
		return fmt.Errorf("PR not eligible for merge")
	}
	latest, err := g.PR(ctx, number)
	if err != nil {
		return err
	}
	if latest.Head.SHA != p.HeadSHA || latest.Draft || latest.Base.Ref != "main" || latest.Base.SHA != p.BaseSHA {
		return fmt.Errorf("%w: PR changed before merge", ErrConflict)
	}
	checks, err := g.Checks(ctx, p.HeadSHA)
	if err != nil {
		return err
	}
	if checks != "passed" {
		return fmt.Errorf("checks not passed")
	}
	if err = g.requireCurrentApproval(ctx, number, p.HeadSHA); err != nil {
		return err
	}
	latest, err = g.PR(ctx, number)
	if err != nil {
		return err
	}
	if latest.Head.SHA != p.HeadSHA || latest.Base.SHA != p.BaseSHA || latest.Draft || latest.State != "open" {
		return fmt.Errorf("%w: candidate changed before merge", ErrConflict)
	}
	return g.call(ctx, "PUT", fmt.Sprintf("%s/pulls/%d/merge", g.repoPath(), number), map[string]any{"sha": p.HeadSHA, "merge_method": "squash"}, nil)
}

func (g *GitHub) requireCurrentApproval(ctx context.Context, number int, head string) error {
	var latestID int64
	state, body := "", ""
	for page := 1; page <= 30; page++ {
		var reviews []struct {
			ID     int64  `json:"id"`
			State  string `json:"state"`
			Body   string `json:"body"`
			Commit string `json:"commit_id"`
			User   struct {
				Login string `json:"login"`
			} `json:"user"`
		}
		if err := g.call(ctx, "GET", fmt.Sprintf("%s/pulls/%d/reviews?per_page=100&page=%d", g.repoPath(), number, page), nil, &reviews); err != nil {
			return err
		}
		for _, review := range reviews {
			if review.User.Login == g.ReviewerLogin && review.Commit == head && review.State != "COMMENTED" && review.State != "PENDING" && review.ID > latestID {
				latestID, state, body = review.ID, review.State, review.Body
			}
		}
		if len(reviews) < 100 {
			if state != "APPROVED" || !strings.Contains(body, "<!-- vdc-review:") {
				return fmt.Errorf("current exact-head native reviewer approval is missing or withdrawn")
			}
			return nil
		}
	}
	return fmt.Errorf("review inventory incomplete")
}

func (g *GitHub) EnsurePR(ctx context.Context, t Task, branch string) (GitHubPR, error) {
	var prs []GitHubPR
	owner := strings.Split(g.Repository, "/")[0]
	query := url.Values{"head": {owner + ":" + branch}, "state": {"all"}, "per_page": {"100"}}
	if err := g.call(ctx, "GET", g.repoPath()+"/pulls?"+query.Encode(), nil, &prs); err != nil {
		return GitHubPR{}, err
	}
	if len(prs) > 0 {
		return prs[0], nil
	}
	body := "Task: " + t.ID + "\n\nOpenSpec: `" + t.SpecChange + "` at `" + t.SpecRevision + "`\nTasks: " + strings.Join(t.SpecTasks, ", ") + "\n\nAcceptance:\n- " + strings.Join(t.Acceptance, "\n- ") + "\n\nHermes/DeepSeek implementation. Independent native Codex review is required. Shared lab deployment is not authorized by this PR."
	var pr GitHubPR
	base := t.BaseBranch
	if base == "" {
		base = "main"
	}
	err := g.call(ctx, "POST", g.repoPath()+"/pulls", map[string]any{"title": t.Title, "head": branch, "base": base, "body": body, "draft": true}, &pr)
	return pr, err
}

// EnsureComment makes the implementation/review discussion replay-safe.
func (g *GitHub) EnsureComment(ctx context.Context, number int, id, text string) error {
	if !ValidID(id) || text == "" {
		return fmt.Errorf("comment identity and content required")
	}
	identity, err := g.Identity(ctx)
	if err != nil {
		return err
	}
	marker := "<!-- vdc-discussion:" + id + " -->"
	for page := 1; page <= 30; page++ {
		var comments []struct {
			Body string `json:"body"`
			User struct {
				Login string `json:"login"`
			} `json:"user"`
		}
		route := fmt.Sprintf("%s/issues/%d/comments?per_page=100&page=%d", g.repoPath(), number, page)
		if err = g.call(ctx, "GET", route, nil, &comments); err != nil {
			return err
		}
		for _, comment := range comments {
			if comment.User.Login == identity && strings.Contains(comment.Body, marker) {
				return nil
			}
		}
		if len(comments) < 100 {
			return g.call(ctx, "POST", fmt.Sprintf("%s/issues/%d/comments", g.repoPath(), number), map[string]string{"body": text + "\n\n" + marker}, nil)
		}
	}
	return fmt.Errorf("discussion inventory incomplete; refusing duplicate comment")
}

// CompleteIssue reconciles the backlog after a verified merge, including retry
// after a coordinator restart. Only the exact task-owned issue can be closed.
func (g *GitHub) CompleteIssue(ctx context.Context, t Task) error {
	parsed, err := url.Parse(t.IssueURL)
	if err != nil {
		return err
	}
	prefix := "/" + g.Repository + "/issues/"
	if parsed.Host != "github.com" || !strings.HasPrefix(parsed.Path, prefix) {
		return fmt.Errorf("task issue belongs to a different repository")
	}
	number, err := strconv.Atoi(strings.TrimPrefix(parsed.Path, prefix))
	if err != nil || number <= 0 {
		return fmt.Errorf("invalid issue number")
	}
	var issue struct {
		Body  string `json:"body"`
		State string `json:"state"`
	}
	route := fmt.Sprintf("%s/issues/%d", g.repoPath(), number)
	if err = g.call(ctx, "GET", route, nil, &issue); err != nil {
		return err
	}
	marker := "<!-- vdc-task:" + t.ID + ":" + t.Digest() + " -->"
	if !strings.Contains(issue.Body, marker) {
		return fmt.Errorf("issue does not match approved task identity")
	}
	if issue.State == "closed" {
		return nil
	}
	return g.call(ctx, "PATCH", route, map[string]string{"state": "closed", "state_reason": "completed"}, nil)
}
