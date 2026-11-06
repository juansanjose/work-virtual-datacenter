package agents

import (
	"context"
	"crypto/sha1" // Git object identity, not an approval/security digest.
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

type candidateFile struct {
	Path, Mode string
	Data       []byte
	Deleted    bool
}
type gitEntry struct{ SHA, Mode string }

func blobID(data []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(data))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}
func permittedPath(name string, allowed []string) bool {
	for _, scope := range allowed {
		if name == scope || strings.HasSuffix(scope, "/") && strings.HasPrefix(name, scope) {
			return true
		}
	}
	return false
}

// Read candidate bytes without executing git, hooks or filters from the worker checkout.
// OpenRoot prevents an in-flight symlink swap from reading host credentials.
func candidateChanges(ctx context.Context, trusted, workspace string, t Task) ([]candidateFile, error) {
	listing, err := git(ctx, trusted, "ls-tree", "-r", "-z", t.BaseCommit)
	if err != nil {
		return nil, err
	}
	base := map[string]gitEntry{}
	for _, record := range strings.Split(string(listing), "\x00") {
		if record == "" {
			continue
		}
		pair := strings.SplitN(record, "\t", 2)
		if len(pair) != 2 {
			return nil, fmt.Errorf("invalid base tree")
		}
		parts := strings.Fields(pair[0])
		if len(parts) != 3 || parts[1] != "blob" {
			return nil, fmt.Errorf("unsupported base tree entry")
		}
		base[pair[1]] = gitEntry{SHA: parts[2], Mode: parts[0]}
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	changes := []candidateFile{}
	seen := map[string]bool{}
	count := 0
	err = filepath.WalkDir(workspace, func(full string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(workspace, full)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		name := filepath.ToSlash(relative)
		if d.Name() == ".git" || d.Name() == "__pycache__" || d.Name() == ".pytest_cache" || d.Name() == "node_modules" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		count++
		if count > 10000 {
			return fmt.Errorf("candidate has too many files")
		}
		seen[name] = true
		var data []byte
		mode := "100644"
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(full)
			if err != nil {
				return err
			}
			old, exists := base[name]
			if exists && old.Mode == "120000" && blobID([]byte(link)) == old.SHA {
				return nil
			}
			return fmt.Errorf("new or modified symlink refused: %s", name)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("non-regular candidate file: %s", name)
		}
		if info.Mode()&0111 != 0 {
			mode = "100755"
		}
		file, err := root.Open(name)
		if err != nil {
			return err
		}
		data, err = io.ReadAll(io.LimitReader(file, (64<<20)+1))
		file.Close()
		if err != nil {
			return err
		}
		if len(data) > 64<<20 {
			return fmt.Errorf("candidate file too large: %s", name)
		}
		old, exists := base[name]
		if exists && old.SHA == blobID(data) && old.Mode == mode {
			return nil
		}
		if !permittedPath(name, t.AllowedPaths) {
			return fmt.Errorf("candidate exceeds approved paths: %s", name)
		}
		if !utf8.ValidString(name) {
			return fmt.Errorf("invalid candidate filename")
		}
		changes = append(changes, candidateFile{Path: name, Mode: mode, Data: data})
		return nil
	})
	if err != nil {
		return nil, err
	}
	for name, old := range base {
		if seen[name] {
			continue
		}
		if !permittedPath(name, t.AllowedPaths) {
			return nil, fmt.Errorf("unapproved deletion: %s", name)
		}
		changes = append(changes, candidateFile{Path: name, Mode: old.Mode, Deleted: true})
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	if len(changes) == 0 {
		return nil, fmt.Errorf("candidate has no changes")
	}
	if len(changes) > 1000 {
		return nil, fmt.Errorf("candidate change is too large")
	}
	return changes, nil
}

func (g *GitHub) Publish(ctx context.Context, t Task, trusted, workspace string) (GitHubPR, error) {
	if err := t.Validate(); err != nil {
		return GitHubPR{}, err
	}
	if t.ApprovalDigest != t.Digest() || t.Status != "review" {
		return GitHubPR{}, fmt.Errorf("publication requires completed approved implementation")
	}
	changes, err := candidateChanges(ctx, trusted, workspace, t)
	if err != nil {
		return GitHubPR{}, err
	}
	var base struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if err = g.call(ctx, "GET", g.repoPath()+"/git/commits/"+t.BaseCommit, nil, &base); err != nil {
		return GitHubPR{}, err
	}
	if base.Tree.SHA == "" {
		return GitHubPR{}, fmt.Errorf("base commit tree missing")
	}
	entries := []map[string]any{}
	for _, change := range changes {
		entry := map[string]any{"path": change.Path, "mode": change.Mode, "type": "blob"}
		if change.Deleted {
			entry["sha"] = nil
		} else {
			var blob struct {
				SHA string `json:"sha"`
			}
			if err = g.call(ctx, "POST", g.repoPath()+"/git/blobs", map[string]string{"content": base64.StdEncoding.EncodeToString(change.Data), "encoding": "base64"}, &blob); err != nil {
				return GitHubPR{}, err
			}
			if blob.SHA != blobID(change.Data) {
				return GitHubPR{}, fmt.Errorf("GitHub blob identity mismatch")
			}
			entry["sha"] = blob.SHA
		}
		entries = append(entries, entry)
	}
	var tree struct {
		SHA string `json:"sha"`
	}
	if err = g.call(ctx, "POST", g.repoPath()+"/git/trees", map[string]any{"base_tree": base.Tree.SHA, "tree": entries}, &tree); err != nil {
		return GitHubPR{}, err
	}
	branch := "agents/" + t.Team + "/" + t.Digest()[:24]
	var refs []struct {
		Ref    string `json:"ref"`
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err = g.call(ctx, "GET", g.repoPath()+"/git/matching-refs/heads/"+branch, nil, &refs); err != nil {
		return GitHubPR{}, err
	}
	parent := t.BaseCommit
	exists := false
	for _, ref := range refs {
		if ref.Ref != "refs/heads/"+branch {
			continue
		}
		parent = ref.Object.SHA
		exists = true
	}
	if exists {
		var commit struct {
			Tree struct {
				SHA string `json:"sha"`
			} `json:"tree"`
		}
		if err = g.call(ctx, "GET", g.repoPath()+"/git/commits/"+parent, nil, &commit); err != nil {
			return GitHubPR{}, err
		}
		if commit.Tree.SHA == tree.SHA {
			return g.EnsurePR(ctx, t, branch)
		}
	}
	var commit struct {
		SHA string `json:"sha"`
	}
	message := t.Title + "\n\nVDC-Task: " + t.ID + "\nSpec-Revision: " + t.SpecRevision
	if err = g.call(ctx, "POST", g.repoPath()+"/git/commits", map[string]any{"message": message, "tree": tree.SHA, "parents": []string{parent}}, &commit); err != nil {
		return GitHubPR{}, err
	}
	if exists {
		err = g.call(ctx, "PATCH", g.repoPath()+"/git/refs/heads/"+branch, map[string]any{"sha": commit.SHA, "force": false}, nil)
	} else {
		err = g.call(ctx, "POST", g.repoPath()+"/git/refs", map[string]string{"ref": "refs/heads/" + branch, "sha": commit.SHA}, nil)
	}
	if err != nil {
		return GitHubPR{}, err
	}
	return g.EnsurePR(ctx, t, branch)
}

func (g *GitHub) Ready(ctx context.Context, number int) error {
	p, err := g.PR(ctx, number)
	if err != nil {
		return err
	}
	if !p.Draft {
		return nil
	}
	if p.NodeID == "" {
		return fmt.Errorf("PR node identity missing")
	}
	var response struct {
		Errors []json.RawMessage          `json:"errors"`
		Data   map[string]json.RawMessage `json:"data"`
	}
	err = g.call(ctx, "POST", "/graphql", map[string]any{"query": "mutation($id:ID!){markPullRequestReadyForReview(input:{pullRequestId:$id}){pullRequest{isDraft}}}", "variables": map[string]string{"id": p.NodeID}}, &response)
	if err != nil {
		return err
	}
	if len(response.Errors) > 0 {
		return fmt.Errorf("GitHub refused marking PR ready")
	}
	return nil
}
