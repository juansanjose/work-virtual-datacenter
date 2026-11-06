package agents

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"
)

func reviewerContainerName(key string, attempt int) string {
	if attempt <= 1 {
		return "vdc-" + key
	}
	return fmt.Sprintf("vdc-%s-a%d", key, attempt)
}

func reviewerTerminalName(key string, attempt int) string {
	if attempt <= 1 {
		return "vdc-" + key
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d", key, attempt)))
	return fmt.Sprintf("vdc-review-%x", sum[:10])
}

func reviewerStopped(ctx context.Context, cfg ExecutorConfig, a Agent) (bool, error) {
	if a.RuntimeAttempt > 0 && !a.RuntimeLaunched {
		return true, nil
	}
	return checkContainerStopped(ctx, cfg, ReviewCheck{Container: reviewerContainerName(a.ID, a.RuntimeAttempt)})
}

func (s *Store) prepareSupervisorRetry(current Agent, head string, terminal Terminal, stopped bool) (Agent, error) {
	if !stopped || (terminal.State != "finished" && (terminal.State != "live" || terminalHasDriver(terminal, "review", "--task", current.RootTask))) {
		return current, fmt.Errorf("previous reviewer termination is not proven")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return current, err
	}
	defer tx.Rollback()
	var a Agent
	if err = get(tx, "agents", current.ID, &a); err != nil {
		return a, err
	}
	if a.TerminalID != current.TerminalID || a.RuntimeAttempt != current.RuntimeAttempt {
		return a, ErrConflict
	}
	if a.RuntimeAttempt >= 3 {
		return a, fmt.Errorf("three reviewer runtime attempts exhausted; operator inspection required")
	}
	var result ReviewResult
	resultErr := get(tx, "reviews", a.ID, &result)
	if resultErr != nil && resultErr != ErrNotFound {
		return a, resultErr
	}
	if resultErr == nil && len(result.Findings) > 0 {
		return a, fmt.Errorf("actual code findings require normal correction")
	}
	var check ReviewCheck
	checkErr := get(tx, "checks", a.ID+":go_test", &check)
	authorized := checkErr == nil && check.HeadSHA == head && check.Status == "retry_authorized" && check.Terminated
	if checkErr == nil && check.HeadSHA == head && check.Status == "passed" && a.RuntimeAttempt > 0 && !a.RuntimeLaunched && (resultErr == ErrNotFound || result.InvalidReason != "") {
		authorized = true
	}
	if checkErr == ErrNotFound && resultErr == nil && result.InvalidReason != "" {
		authorized = true
	}
	if !authorized {
		return a, fmt.Errorf("exact tooling retry has not been authorized")
	}
	if a.RuntimeAttempt < 1 {
		a.RuntimeAttempt = 1
	}
	a.RuntimeAttempt++
	a.RuntimeLaunched = false
	a.TerminalID = ""
	a.Status = "registered"
	a.Activity = "Authorized tooling retry after verified prior termination"
	a.Heartbeat = time.Now().UTC()
	if err = put(tx, fmt.Sprintf("review:retry:%s:%d", a.ID, a.RuntimeAttempt), "agents", a.ID, "operator-recovery", a); err != nil {
		return a, err
	}
	return a, tx.Commit()
}

func watchReviewScope(ctx context.Context, s *Store, intent Task, stop func()) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			var current Task
			if s.Get("tasks", intent.ID, &current) != nil || current.Status != "review" || current.Digest() != intent.Digest() || current.ApprovalDigest != current.Digest() {
				stop()
				return
			}
		}
	}
}
