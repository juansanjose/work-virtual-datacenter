package deploy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func mergeEvent(repo, commit string) Event {
	ev := Event{After: commit}
	ev.Repository.FullName = repo
	ev.PullRequest = &struct {
		Number         int    `json:"number"`
		Merged         bool   `json:"merged"`
		MergeCommitSHA string `json:"merge_commit_sha"`
		Base           struct {
			Ref string `json:"ref"`
		} `json:"base"`
	}{Number: 7, Merged: true, MergeCommitSHA: commit}
	ev.PullRequest.Base.Ref = "main"
	return ev
}

func TestVerifySignatureAcceptsItsOwnSignatureAndNothingElse(t *testing.T) {
	body := []byte(`{"hello":"world"}`)
	good := sign("s3cret", body)
	if err := VerifySignature([]byte("s3cret"), body, good); err != nil {
		t.Fatalf("a correctly signed body must verify: %v", err)
	}
	if err := VerifySignature([]byte("s3cret"), body, sign("wrong", body)); err == nil {
		t.Fatal("a signature from another secret must not verify")
	}
	if err := VerifySignature([]byte("s3cret"), append(body, ' '), good); err == nil {
		t.Fatal("a body that changed by one byte must not verify")
	}
	if err := VerifySignature([]byte("s3cret"), body, ""); err == nil {
		t.Fatal("an unsigned event must not verify")
	}
	if err := VerifySignature([]byte("s3cret"), body, "sha1=deadbeef"); err == nil {
		t.Fatal("an algorithm this code does not implement must be refused rather than accepted")
	}
	if err := VerifySignature(nil, body, good); err == nil {
		t.Fatal("no configured secret must be an error, not a bypass")
	}
}

// The body is signed as sent: a signature over a reserialised payload proves nothing about what
// arrived, which is why this takes raw bytes.
func TestVerifySignatureIsOverTheRawBytes(t *testing.T) {
	compact := []byte(`{"a":1,"b":2}`)
	spaced := []byte("{\"a\":1, \"b\":2}")
	if err := VerifySignature([]byte("k"), spaced, sign("k", compact)); err == nil {
		t.Fatal("whitespace is part of the body and must be part of the signature")
	}
}

func TestDecideAcceptsAMergeIntoMain(t *testing.T) {
	commit := "0123456789abcdef0123456789abcdef01234567"
	d := Decide(mergeEvent("juansanjose/virtual-datacenter", commit), Context{TreeCommit: commit, ArtifactRevision: "abc+1234"})
	if !d.Deploy {
		t.Fatalf("a merge into main at the tree's commit must deploy: %s", d.Reason)
	}
	if d.PR != 7 {
		t.Fatalf("the pull request number should be carried through, got %d", d.PR)
	}
	if !strings.Contains(d.DeploymentID, "0123456789ab") {
		t.Fatalf("the deployment id should name the commit: %s", d.DeploymentID)
	}
}

func TestDecideRefusesAnUnmergedPullRequest(t *testing.T) {
	ev := mergeEvent("r", "abc1234567890")
	ev.PullRequest.Merged = false
	if d := Decide(ev, Context{TreeCommit: ev.Commit()}); d.Deploy {
		t.Fatalf("an unmerged pull request must not deploy (reason: %s)", d.Reason)
	}
}

func TestDecideRefusesAMergeIntoAnotherBranch(t *testing.T) {
	ev := mergeEvent("r", "abc1234567890")
	ev.PullRequest.Base.Ref = "release-1"
	if d := Decide(ev, Context{TreeCommit: ev.Commit()}); d.Deploy {
		t.Fatalf("a merge into another branch must not deploy (reason: %s)", d.Reason)
	}
}

func TestDecideRefusesAPushToAnotherBranch(t *testing.T) {
	ev := Event{Ref: "refs/heads/topic", After: "abc1234567890"}
	ev.Repository.FullName = "r"
	if d := Decide(ev, Context{TreeCommit: ev.Commit()}); d.Deploy {
		t.Fatalf("a push to a topic branch must not deploy (reason: %s)", d.Reason)
	}
	ev.Ref = "refs/heads/main"
	if d := Decide(ev, Context{TreeCommit: ev.Commit()}); !d.Deploy {
		t.Fatalf("a push to main must deploy: %s", d.Reason)
	}
}

// The case the policy exists for: the event is fine, but the artifacts on disk are not the ones it
// names, so deploying would ship something nobody reviewed.
func TestDecideRefusesWhenTheTreeHasMovedOn(t *testing.T) {
	ev := mergeEvent("r", "aaaaaaaaaaaaaaaaaaaa")
	d := Decide(ev, Context{TreeCommit: "bbbbbbbbbbbbbbbbbbbb", ArtifactRevision: "rev+1"})
	if d.Deploy {
		t.Fatal("a superseded event must not deploy")
	}
	if !strings.Contains(d.Reason, "superseded") {
		t.Fatalf("the refusal must say what happened: %s", d.Reason)
	}
	if !strings.Contains(d.Reason, "aaaaaaaaaaaa") || !strings.Contains(d.Reason, "bbbbbbbbbbbb") {
		t.Fatalf("the refusal must name both revisions: %s", d.Reason)
	}
}

func TestDecideRefusesAnEventWithNoCommitOrRepository(t *testing.T) {
	ev := mergeEvent("", "abc1234567890")
	if d := Decide(ev, Context{TreeCommit: "abc1234567890"}); d.Deploy {
		t.Fatal("an event with no repository must not deploy")
	}
	ev = mergeEvent("r", "")
	if d := Decide(ev, Context{TreeCommit: "abc1234567890"}); d.Deploy {
		t.Fatal("an event with no commit must not deploy")
	}
}

func TestDecideRefusesWithoutAGitTree(t *testing.T) {
	ev := mergeEvent("r", "abc1234567890")
	ev.After = ""
	ev.PullRequest.MergeCommitSHA = ""
	if d := Decide(ev, Context{TreeCommit: "abc1234567890"}); d.Deploy {
		t.Fatal("an event with no commit at all must not deploy")
	}
	if d := Decide(mergeEvent("r", "abc1234567890"), Context{}); d.Deploy {
		t.Fatal("a checkout with no commit cannot be compared, so it must not deploy")
	}
}

// The identity has to be stable across replays and specific to what is being deployed.
func TestDeploymentIDIsStableAndSpecific(t *testing.T) {
	a := DeploymentID("juansanjose/virtual-datacenter", "0123456789abcdef", "rev+1")
	if a != DeploymentID("juansanjose/virtual-datacenter", "0123456789abcdef", "rev+1") {
		t.Fatal("the same deployment must always have the same id")
	}
	if a == DeploymentID("juansanjose/virtual-datacenter", "ffffffffffffffff", "rev+1") {
		t.Fatal("another commit is another deployment")
	}
	if a == DeploymentID("juansanjose/virtual-datacenter", "0123456789abcdef", "rev+2") {
		t.Fatal("another artifact revision is another deployment")
	}
	if strings.ContainsAny(a, "/+ ") {
		t.Fatalf("the id has to survive being used as a workflow id and in logs: %s", a)
	}
}
