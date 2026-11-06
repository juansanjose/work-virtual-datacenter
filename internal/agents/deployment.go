package agents

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"time"
)

// Deployment is an immutable authorization request, separate from task approval
// and merge. No worker or scheduler consumes it to execute host commands.
type Deployment struct {
	ID             string    `json:"id"`
	TaskID         string    `json:"task_id"`
	Commit         string    `json:"commit"`
	Artifact       string    `json:"artifact"`
	Action         string    `json:"action"`
	Targets        []string  `json:"targets"`
	Expires        time.Time `json:"expires"`
	ApprovalDigest string    `json:"approval_digest,omitempty"`
	ApprovedBy     string    `json:"approved_by,omitempty"`
	ApprovedAt     time.Time `json:"approved_at,omitempty"`
}

var artifactDigest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

func (d Deployment) Digest() string {
	d.ApprovalDigest, d.ApprovedBy, d.ApprovedAt = "", "", time.Time{}
	d.Targets = append([]string(nil), d.Targets...)
	sort.Strings(d.Targets)
	b, _ := json.Marshal(d)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (d Deployment) validate(now time.Time) error {
	if !ValidID(d.ID) || !ValidID(d.TaskID) || !commitID.MatchString(d.Commit) || !artifactDigest.MatchString(d.Artifact) || (d.Action != "deploy" && d.Action != "rollback") || len(d.Targets) == 0 || len(d.Targets) > 32 || !d.Expires.After(now) || d.Expires.After(now.Add(24*time.Hour)) {
		return fmt.Errorf("deployment requires exact task, commit, sha256 artifact, deploy/rollback action, targets and expiry within 24 hours")
	}
	seen := map[string]bool{}
	for _, target := range d.Targets {
		if !ValidID(target) || seen[target] {
			return fmt.Errorf("deployment targets must be distinct explicit identifiers")
		}
		seen[target] = true
	}
	return nil
}

func (s *Store) ProposeDeployment(d Deployment, actor string, now time.Time) error {
	if err := d.validate(now); err != nil {
		return err
	}
	d.ApprovalDigest, d.ApprovedBy, d.ApprovedAt = "", "", time.Time{}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var task Task
	if err = get(tx, "tasks", d.TaskID, &task); err != nil {
		return err
	}
	var old Deployment
	if err = get(tx, "deployments", d.ID, &old); err == nil {
		if old.Digest() == d.Digest() {
			return nil
		}
		return fmt.Errorf("%w: deployment intent is immutable", ErrConflict)
	} else if err != ErrNotFound {
		return err
	}
	if err = put(tx, "deployment:propose:"+d.ID, "deployments", d.ID, actor, d); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ApproveDeployment(id, digest, actor string, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var d Deployment
	if err = get(tx, "deployments", id, &d); err != nil {
		return err
	}
	if err = d.validate(now); err != nil {
		return err
	}
	if digest != d.Digest() {
		return fmt.Errorf("%w: exact deployment digest required", ErrConflict)
	}
	if d.ApprovalDigest == digest {
		return nil
	}
	d.ApprovalDigest, d.ApprovedBy, d.ApprovedAt = digest, actor, now.UTC()
	if err = put(tx, "deployment:approve:"+id+":"+digest, "deployments", id, actor, d); err != nil {
		return err
	}
	return tx.Commit()
}

// AuthorizesDeployment must be checked against freshly resolved artifact and
// targets by any future fixed deployment executor. Merge is never consulted.
func (d Deployment) AuthorizesDeployment(commit, artifact, action string, targets []string, now time.Time) bool {
	actual := d
	actual.Commit, actual.Artifact, actual.Action, actual.Targets = commit, artifact, action, targets
	return d.ApprovedBy != "" && d.validate(now) == nil && d.ApprovalDigest == d.Digest() && actual.Digest() == d.Digest()
}
