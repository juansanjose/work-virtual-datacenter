// Package deploy is the merge-triggered deployment entry point: a signed webhook event in, an
// authenticated decision about what to deploy, and a deployment with a stable identity.
//
// The three things this package exists to get right, because they are the ones a reviewer would
// ask about:
//
//   - authentication: the event is signed, and an unsigned or badly signed event is a credential
//     failure, not a policy refusal. It never reaches the decision.
//   - identity: the deployment ID is derived from the repository, the merge commit and the artifact
//     revision, so a replayed event (a retried webhook, a duplicate delivery) addresses the SAME
//     deployment instead of starting a second rollout.
//   - staleness: the artifacts on disk have to be the ones the event names. If the tree has moved
//     on, the reviewed bytes are not the ones that would be deployed, and that is a refusal with
//     the two revisions in the message rather than a silent deployment of something else.
package deploy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// SignatureHeader is the header a GitHub-style webhook delivers the signature in.
const SignatureHeader = "X-Hub-Signature-256"

// Event is the part of a webhook payload this lab cares about, in the shape GitHub sends it.
type Event struct {
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	// Ref is set for a push ("refs/heads/main"); a pull_request event carries the PR instead.
	Ref         string `json:"ref"`
	After       string `json:"after"`
	PullRequest *struct {
		Number         int    `json:"number"`
		Merged         bool   `json:"merged"`
		MergeCommitSHA string `json:"merge_commit_sha"`
		Base           struct {
			Ref string `json:"ref"`
		} `json:"base"`
	} `json:"pull_request"`
	HeadCommit struct {
		ID      string `json:"id"`
		Message string `json:"message"`
	} `json:"head_commit"`
}

// Commit is the commit this event is about, whichever shape it arrived in.
func (e Event) Commit() string {
	if e.PullRequest != nil && e.PullRequest.MergeCommitSHA != "" {
		return e.PullRequest.MergeCommitSHA
	}
	if e.After != "" {
		return e.After
	}
	return e.HeadCommit.ID
}

// VerifySignature checks the HMAC of the raw request body.
//
// The body, not a parsed form of it: re-serialising a JSON payload can change whitespace and key
// order, and a signature over a reserialised body verifies nothing about what was sent.
func VerifySignature(secret, body []byte, header string) error {
	if len(secret) == 0 {
		return fmt.Errorf("no webhook secret configured")
	}
	if header == "" {
		return fmt.Errorf("no %s header: an unsigned event cannot be authenticated", SignatureHeader)
	}
	want := strings.TrimSpace(header)
	algo := "sha256"
	if i := strings.Index(want, "="); i > 0 {
		algo = want[:i]
		want = want[i+1:]
	}
	if algo != "sha256" {
		return fmt.Errorf("unsupported signature algorithm %q (only sha256 is accepted)", algo)
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	got := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(got), []byte(strings.ToLower(want))) {
		return fmt.Errorf("signature does not verify")
	}
	return nil
}

// Context is what the decision needs to know about the world it is making a decision in.
type Context struct {
	// TreeCommit is the commit the working tree is at (the artifacts on disk come from it).
	TreeCommit string
	// ArtifactRevision is the renderer's input revision from the manifest being deployed.
	ArtifactRevision string
	// BaseBranch is the branch a merge must land on.
	BaseBranch string
}

// Decision is what the entry point decided, and why. It is returned rather than an error so the
// caller can print the reason a deployment did not happen: "refused because" is information an
// operator needs, and an error string would hide it in a log line.
type Decision struct {
	Deploy       bool
	Reason       string
	DeploymentID string
	Commit       string
	PR           int
	Repository   string
}

// Decide applies the deployment policy.
func Decide(ev Event, ctx Context) Decision {
	base := ctx.BaseBranch
	if base == "" {
		base = "main"
	}
	d := Decision{Commit: ev.Commit(), Repository: ev.Repository.FullName}
	if ev.PullRequest != nil {
		d.PR = ev.PullRequest.Number
	}

	switch {
	case d.Repository == "":
		d.Reason = "the event names no repository"
		return d
	case d.Commit == "":
		d.Reason = "the event names no commit"
		return d
	case ev.PullRequest != nil:
		if !ev.PullRequest.Merged {
			d.Reason = fmt.Sprintf("pull request #%d is not merged; deployments come from merges", ev.PullRequest.Number)
			return d
		}
		if ev.PullRequest.Base.Ref != base {
			d.Reason = fmt.Sprintf("pull request #%d targets %q, not %q", ev.PullRequest.Number, ev.PullRequest.Base.Ref, base)
			return d
		}
	case ev.Ref != "" && ev.Ref != "refs/heads/"+base:
		d.Reason = fmt.Sprintf("the event is a push to %q, not to %q", ev.Ref, "refs/heads/"+base)
		return d
	}

	// The artifacts on disk must be the ones this event names. Anything else means the reviewed
	// bytes are not what would be deployed, and the two revisions belong in the message.
	if ctx.TreeCommit == "" {
		d.Reason = "the working tree has no commit to compare against (not a git checkout?)"
		return d
	}
	if !sameCommit(ctx.TreeCommit, d.Commit) {
		d.Reason = fmt.Sprintf(
			"superseded: the event names commit %s but the artifacts on disk come from %s; "+
				"re-render from the commit that merged them, or re-run the deployment for that commit",
			short(d.Commit), short(ctx.TreeCommit))
		return d
	}

	d.Deploy = true
	d.DeploymentID = DeploymentID(d.Repository, d.Commit, ctx.ArtifactRevision)
	d.Reason = fmt.Sprintf("merge %s into %s, artifacts from revision %s", short(d.Commit), base, ctx.ArtifactRevision)
	return d
}

// DeploymentID is the stable identity of one deployment.
//
// Derived from the repository, the merge commit and the artifact revision -- never from the clock.
// A replayed event therefore addresses the same deployment, and the workflow ID derived from it
// makes the second submission a no-op instead of a second rollout.
func DeploymentID(repository, commit, artifactRevision string) string {
	return fmt.Sprintf("deploy:%s:%s:%s", sanitize(repository), short(commit), sanitize(artifactRevision))
}

func sameCommit(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	return a == b || (len(a) >= 7 && strings.HasPrefix(b, a)) || (len(b) >= 7 && strings.HasPrefix(a, b))
}

func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

func sanitize(s string) string {
	return strings.NewReplacer("/", "-", "+", "-", " ", "-", ":", "-").Replace(s)
}
