package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// ImportReview is an operator-only adoption of an already implemented PR. It
// never dispatches Hermes, reserves implementation spend, or permits auto-merge.
func ImportReview(ctx context.Context, cfg ExecutorConfig, t Task, number int, head string) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("operator root context required")
	}
	if !t.ReviewOnly || t.AllowResearch || number < 1 || !commitID.MatchString(head) {
		return fmt.Errorf("review-only task and exact PR number/head required")
	}
	if err := t.Validate(); err != nil {
		return err
	}
	if t.Repository != "github.com/"+cfg.GitHubRepository || cfg.Repositories[t.Repository] == "" {
		return fmt.Errorf("unconfigured candidate repository")
	}
	g, err := loadGitHub(cfg, false)
	if err != nil {
		return err
	}
	p, err := g.PR(ctx, number)
	if err != nil {
		return err
	}
	base := t.BaseBranch
	if base == "" {
		base = "main"
	}
	if p.Head.SHA != head || p.Base.Ref != base || p.Base.SHA != t.BaseCommit || p.State != "open" || p.Merged {
		return fmt.Errorf("candidate head/base/state differs from exact requested review")
	}
	files, err := g.PRFiles(ctx, p)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("empty candidate")
	}
	for _, f := range files {
		for _, name := range []string{f.Filename, f.Previous} {
			if name == "" {
				continue
			}
			allowed := false
			for _, scope := range t.AllowedPaths {
				if name == scope || strings.HasSuffix(scope, "/") && strings.HasPrefix(name, scope) {
					allowed = true
				}
			}
			if !allowed || path.Clean(name) != name || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "../") {
				return fmt.Errorf("candidate exceeds approved path: %s", name)
			}
		}
	}
	s, err := Open(filepath.Join(cfg.StateDir, "state", "agents.db"))
	if err != nil {
		return err
	}
	defer s.Close()
	if err = s.CreateTask(t, "operator-import"); err != nil {
		return err
	}
	return s.adoptReview(t, p.URL, head)
}

func (s *Store) adoptReview(intent Task, url, head string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var t Task
	if err = get(tx, "tasks", intent.ID, &t); err != nil {
		return err
	}
	if !t.ReviewOnly || t.Digest() != intent.Digest() || !commitID.MatchString(head) {
		return fmt.Errorf("%w: exact review-only intent required", ErrConflict)
	}
	if t.Status != "proposed" && t.Status != "review" && t.Status != "blocked" {
		return fmt.Errorf("%w: candidate cannot be adopted from %s", ErrConflict, t.Status)
	}
	all, err := list(tx, "tasks")
	if err != nil {
		return err
	}
	for _, raw := range all {
		var other Task
		if err = json.Unmarshal(raw, &other); err != nil {
			return err
		}
		if other.ID != t.ID && other.Repository == t.Repository && other.PRURL == url && other.Status != "blocked" && other.Status != "cancelled" && other.Status != "completed" {
			return fmt.Errorf("%w: PR already has an active candidate", ErrConflict)
		}
	}
	var prior struct {
		Head string `json:"head"`
	}
	if err = get(tx, "candidate_reviews", t.ID, &prior); err == nil && prior.Head == head && t.Status == "review" && t.PRURL == url {
		return nil
	} else if err != nil && err != ErrNotFound {
		return err
	}
	t.ApprovalDigest = t.Digest()
	t.PRURL = url
	t.Status = "review"
	t.Error = ""
	t.Updated = time.Now().UTC()
	if err = put(tx, NewID(), "candidate_reviews", t.ID, "operator", map[string]string{"head": head, "url": url, "digest": t.Digest()}); err != nil {
		return err
	}
	if err = put(tx, NewID(), "tasks", t.ID, "operator", t); err != nil {
		return err
	}
	return tx.Commit()
}
