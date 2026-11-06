package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// RetryToolingReview is an operator-only recovery for a review that produced no
// code findings and never executed independent checks. Actual findings cannot
// be cleared through this path. It preserves the immutable PR head and task.
func RetryToolingReview(ctx context.Context, cfg ExecutorConfig, id, head string) error {
	if !ValidID(id) || !commitID.MatchString(head) {
		return fmt.Errorf("exact task and head required")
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
	if t.Status != "changes_requested" || t.ApprovalDigest != t.Digest() {
		return ErrConflict
	}
	key := reviewKey(id, head)
	var result ReviewResult
	if err = s.Get("reviews", key, &result); err != nil {
		return err
	}
	if result.HeadSHA != head || result.Verdict != "changes_requested" || len(result.Findings) != 0 {
		return fmt.Errorf("code review findings cannot be cleared by tooling recovery")
	}
	var check ReviewCheck
	if err = s.Get("checks", key+":go_test", &check); err != ErrNotFound {
		return fmt.Errorf("independent checks exist or cannot be verified; operator inspection required")
	}
	g, err := loadGitHub(cfg, false)
	if err != nil {
		return err
	}
	parts := strings.Split(strings.TrimRight(t.PRURL, "/"), "/")
	number, err := strconv.Atoi(parts[len(parts)-1])
	if err != nil {
		return err
	}
	pr, err := g.PR(ctx, number)
	if err != nil {
		return err
	}
	if pr.Head.SHA != head {
		return fmt.Errorf("PR head changed")
	}
	var reviews []struct {
		ID     int64  `json:"id"`
		Body   string `json:"body"`
		State  string `json:"state"`
		Commit string `json:"commit_id"`
		User   struct {
			Login string `json:"login"`
		} `json:"user"`
	}
	if err = g.call(ctx, "GET", fmt.Sprintf("%s/pulls/%d/reviews?per_page=100", g.repoPath(), number), nil, &reviews); err != nil {
		return err
	}
	if len(reviews) >= 100 {
		return fmt.Errorf("review inventory incomplete")
	}
	found := false
	for _, r := range reviews {
		if r.User.Login == cfg.ReviewerLogin && r.Commit == head && strings.Contains(r.Body, "<!-- vdc-review:"+result.ID+" -->") {
			found = true
			if r.State == "DISMISSED" {
				continue
			}
			if r.State != "CHANGES_REQUESTED" {
				return fmt.Errorf("unexpected review state")
			}
			if err = g.call(ctx, "PUT", fmt.Sprintf("%s/pulls/%d/reviews/%d/dismissals", g.repoPath(), number, r.ID), map[string]string{"message": "Supervisor tooling failed before any independent checks or code findings. Re-running native Codex review of the same immutable PR head after repairing the review runtime."}, nil); err != nil {
				return err
			}
		}
	}
	if !found {
		return fmt.Errorf("exact platform review not found")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current Task
	if err = get(tx, "tasks", id, &current); err != nil {
		return err
	}
	if current.Status != t.Status || current.Attempt != t.Attempt || current.Digest() != t.Digest() {
		return ErrConflict
	}
	result.InvalidReason = "supervisor tool host unavailable; no code inspection or independent checks"
	if err = put(tx, NewID(), "reviews", key, "operator-recovery", result); err != nil {
		return err
	}
	raw, err := list(tx, "prs")
	if err != nil {
		return err
	}
	for _, b := range raw {
		var p PullRequest
		if err = json.Unmarshal(b, &p); err != nil {
			return err
		}
		if p.TaskID != id {
			continue
		}
		if p.HeadSHA != head {
			return ErrConflict
		}
		p.Review = "pending"
		p.ReviewedSHA = ""
		p.Eligible = false
		p.LowRisk = false
		if p.Rounds > 0 {
			p.Rounds--
		}
		if err = put(tx, NewID(), "prs", p.ID, "operator-recovery", p); err != nil {
			return err
		}
	}
	current.Status = "review"
	current.Error = ""
	current.Updated = time.Now().UTC()
	if err = put(tx, NewID(), "tasks", id, "operator-recovery", current); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	_, err = s.Message(Message{ID: "tooling-reset-" + result.ID, Team: t.Team, TaskID: id, Author: "operator-recovery", Text: "The earlier request for changes was caused solely by unavailable supervisor tools and has been dismissed. It is not an implementation finding. The same PR head is awaiting a new independent review.", Created: time.Now().UTC()})
	return err
}

// AuthorizeCheckRetry reopens only an infrastructure failure, never a failing
// code assertion. The prior evidence stays in the append-only event history.
func AuthorizeCheckRetry(cfg ExecutorConfig, id, head string) error {
	if !ValidID(id) || !commitID.MatchString(head) {
		return fmt.Errorf("exact task and head required")
	}
	s, err := Open(filepath.Join(cfg.StateDir, "state", "agents.db"))
	if err != nil {
		return err
	}
	defer s.Close()
	key := reviewKey(id, head)
	var expected ReviewCheck
	if err = s.Get("checks", key+":go_test", &expected); err != nil {
		return err
	}
	if !expected.Terminated {
		proof, stop := context.WithTimeout(context.Background(), 15*time.Second)
		stopped, e := checkContainerStopped(proof, cfg, expected)
		stop()
		if e != nil || !stopped {
			return fmt.Errorf("prior check termination is not proven")
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var t Task
	if err = get(tx, "tasks", id, &t); err != nil {
		return err
	}
	if t.Status != "review" || t.ApprovalDigest != t.Digest() {
		return ErrConflict
	}
	var check ReviewCheck
	if err = get(tx, "checks", key+":go_test", &check); err != nil {
		return err
	}
	if check.Attempt != expected.Attempt || check.Container != expected.Container || check.Status != expected.Status {
		return ErrConflict
	}
	check.Terminated = true
	if check.HeadSHA != head || (check.Status != "unknown" && check.Status != "unavailable" && !(check.Status == "failed" && reviewInfrastructureFailure(check.Output))) {
		return fmt.Errorf("only a proven infrastructure check failure can be retried")
	}
	var result ReviewResult
	if e := get(tx, "reviews", key, &result); e == nil {
		if len(result.Findings) > 0 {
			return fmt.Errorf("code findings require normal correction")
		}
		result.InvalidReason = "independent check environment failed; retry authorized"
		if err = put(tx, NewID(), "reviews", key, "operator-recovery", result); err != nil {
			return err
		}
	} else if e != ErrNotFound {
		return e
	}
	check.Status = "retry_authorized"
	check.Observed = time.Now().UTC()
	if err = put(tx, NewID(), "checks", check.ID, "operator-recovery", check); err != nil {
		return err
	}
	return tx.Commit()
}
