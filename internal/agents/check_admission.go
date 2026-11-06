package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"time"
)

var reviewCheckSlot = make(chan struct{}, 1)

func checkHoldsLease(c ReviewCheck) bool {
	return !c.Terminated && (c.Status == "running" || c.Status == "unknown" || c.Status == "unavailable")
}

func (s *Store) admitReviewCheck(review ReviewContext, name string) (ReviewCheck, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return ReviewCheck{}, false, err
	}
	defer tx.Rollback()
	id := review.ID + ":" + name
	var previous ReviewCheck
	if err = get(tx, "checks", id, &previous); err == nil {
		if previous.HeadSHA != review.HeadSHA {
			return previous, false, ErrConflict
		}
		if previous.Status == "passed" || previous.Status == "failed" {
			return previous, true, nil
		}
		if previous.Status != "retry_authorized" {
			return previous, false, fmt.Errorf("check outcome unresolved; inspect existing check before retry")
		}
		if !previous.Terminated {
			return previous, false, fmt.Errorf("prior check termination is not proven")
		}
	} else if err != ErrNotFound {
		return previous, false, err
	}
	rows, err := list(tx, "checks")
	if err != nil {
		return previous, false, err
	}
	for _, raw := range rows {
		var current ReviewCheck
		if err = json.Unmarshal(raw, &current); err != nil {
			return previous, false, err
		}
		if checkHoldsLease(current) {
			return previous, false, fmt.Errorf("%w: shared credential-free check slot is occupied or unresolved", ErrConflict)
		}
	}
	check := ReviewCheck{Attempt: previous.Attempt + 1, ID: id, HeadSHA: review.HeadSHA, Name: name, Status: "running", Observed: time.Now().UTC()}
	check.Container = fmt.Sprintf("vdc-check-%s-%s-a%d", review.ID, name, check.Attempt)
	if err = put(tx, fmt.Sprintf("check:start:%s:%d", id, check.Attempt), "checks", id, "review-executor", check); err != nil {
		return check, false, err
	}
	return check, false, tx.Commit()
}

func checkContainerStopped(ctx context.Context, cfg ExecutorConfig, check ReviewCheck) (bool, error) {
	if check.Container == "" {
		return false, fmt.Errorf("exact check container handle missing")
	}
	b, err := exec.CommandContext(ctx, "docker", "inspect", check.Container).Output()
	if err != nil {
		return false, err
	}
	var rows []struct {
		State struct {
			Status  string
			Running bool
			Pid     int
		}
		Config struct{ Image string }
	}
	if err = json.Unmarshal(b, &rows); err != nil {
		return false, err
	}
	if len(rows) != 1 || rows[0].Config.Image != cfg.Image {
		return false, fmt.Errorf("exact check image is not proven")
	}
	state := rows[0].State
	return (state.Status == "exited" || state.Status == "dead") && !state.Running && state.Pid == 0, nil
}
