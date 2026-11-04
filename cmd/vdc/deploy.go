package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"go.temporal.io/sdk/client"

	"github.com/juansanjose/virtual-datacenter/internal/deploy"
	"github.com/juansanjose/virtual-datacenter/internal/devices"
	"github.com/juansanjose/virtual-datacenter/internal/drift"
	"github.com/juansanjose/virtual-datacenter/internal/render"
	"github.com/juansanjose/virtual-datacenter/internal/temporalwf"
)

// deployCmd is the merge-triggered deployment entry point.
//
// The order of what it does is the design, and it is deliberate:
//
//  1. authenticate the event (an unsigned or badly signed event is a credential failure, not a
//     policy refusal);
//  2. decide against the documented policy (merged into main, and the artifacts on disk are the ones
//     the event names -- otherwise the reviewed bytes are not what would be deployed);
//  3. build the deployment from the manifest, which refuses if an artifact no longer hashes to what
//     the manifest recorded;
//  4. check the fabric against its baseline and refuse unexplained drift;
//  5. submit under a deployment ID derived from the repository, the commit and the artifact revision,
//     so a replayed event addresses the same deployment instead of starting a second rollout.
//
// Nothing is read, rendered or submitted before step 1, and nothing is submitted before step 4.
func deployCmd(args []string) int {
	fs := flag.NewFlagSet("deploy", flag.ContinueOnError)
	eventPath := fs.String("event", "", "raw webhook payload file (required)")
	signature := fs.String("signature", "", "value of the X-Hub-Signature-256 header")
	signatureFile := fs.String("signature-file", "", "file holding that header value")
	secretFile := fs.String("secret-file", "", "file holding the webhook secret (default: VDC_WEBHOOK_SECRET)")
	manifestPath := fs.String("manifest", "artifacts/fabric-a/manifest.json", "artifact manifest to deploy")
	invPath := fs.String("inventory", defaultInventory, "fabric inventory file")
	intendedDir := fs.String("intended-dir", drift.DefaultDir, "intended state directory used for the baseline check")
	baseBranch := fs.String("base-branch", "main", "the branch a merge must land on")
	addr := fs.String("address", defaultTemporalAddress, "Temporal frontend")
	ns := fs.String("namespace", "default", "Temporal namespace")
	queue := fs.String("task-queue", temporalwf.TaskQueue, "task queue")
	canary := fs.String("canary", "", "device to use as the canary (default: the change's first step)")
	wait := fs.Duration("wait", 10*time.Minute, "how long to wait for the deployment")
	window := fs.Duration("verify-window", 45*time.Second, "how long verification waits for convergence")
	allowDrift := fs.Bool("allow-drift", false, "deploy even though the fabric does not match its baseline")
	dryRun := fs.Bool("dry-run", false, "decide and check, but submit nothing")
	asJSON := fs.Bool("json", false, "emit the deployment record as JSON")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	if *eventPath == "" {
		fmt.Fprintln(os.Stderr, "error: --event is required")
		return exitError
	}

	// 1. Authentication.
	body, err := os.ReadFile(*eventPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: read event %s: %v\n", *eventPath, err)
		return exitError
	}
	secret, err := webhookSecret(*secretFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	header := *signature
	if header == "" && *signatureFile != "" {
		b, err := os.ReadFile(*signatureFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: read signature %s: %v\n", *signatureFile, err)
			return exitError
		}
		header = strings.TrimSpace(string(b))
	}
	if err := deploy.VerifySignature(secret, body, header); err != nil {
		fmt.Fprintf(os.Stderr, "error: event rejected: %v\n", err)
		return exitError
	}

	// 2. Policy.
	var ev deploy.Event
	if err := json.Unmarshal(body, &ev); err != nil {
		fmt.Fprintf(os.Stderr, "error: the event body is not JSON: %v\n", err)
		return exitError
	}
	revision, err := deploy.ManifestRevision(*manifestPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	commit, err := treeCommit()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	decision := deploy.Decide(ev, deploy.Context{
		TreeCommit:       commit,
		ArtifactRevision: revision,
		BaseBranch:       *baseBranch,
	})
	if !decision.Deploy {
		fmt.Fprintf(os.Stderr, "refused: %s\n", decision.Reason)
		return exitValidation
	}

	// 3. The reviewed bytes, and only those.
	fab, devs, err := loadFabric(*invPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	manifest, err := render.LoadManifest(*manifestPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	// The bytes on disk must be the bytes in the commit the event names. Comparing the event's commit
	// with HEAD is not enough: an artifact rendered from an uncommitted change leaves HEAD alone.
	if err := deploy.ArtifactsInCommit(decision.Commit, manifest, *manifestPath); err != nil {
		fmt.Fprintf(os.Stderr, "refused: %v\n", err)
		return exitValidation
	}
	ch, summaries, err := deploy.ChangeFromManifest(*manifestPath, fab)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return exitValidation
	}

	// 4. The fabric must be where the deployment thinks it is starting from.
	drifted := baselineDrift(devs, *intendedDir)
	if len(drifted) > 0 && !*allowDrift {
		fmt.Fprintf(os.Stderr, "refused: the fabric does not match its baseline, so a change cannot be attributed to it:\n")
		for _, d := range drifted {
			fmt.Fprintf(os.Stderr, "  %s\n", d)
		}
		fmt.Fprintf(os.Stderr, "(re-render and reconcile first, or pass --allow-drift to document that you meant it)\n")
		return exitVerify
	}

	record := deploymentRecord{
		Repository:   decision.Repository,
		Commit:       decision.Commit,
		Artifacts:    summaries,
		Revision:     revision,
		ChangeID:     ch.ID,
		DeploymentID: decision.DeploymentID,
	}
	if decision.PR != 0 {
		record.PullRequest = decision.PR
	}
	if len(drifted) > 0 {
		record.Notes = append(record.Notes, fmt.Sprintf("deployed with %d unexplained drift(s): %s", len(drifted), strings.Join(drifted, "; ")))
	}

	if *dryRun {
		record.Outcome = "would-deploy"
		report(record, *asJSON)
		return exitOK
	}

	// 5. Deploy, under an identity derived from what is being deployed.
	c, err := client.Dial(client.Options{HostPort: *addr, Namespace: *ns})
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: cannot reach Temporal at %s: %v\n", *addr, err)
		return exitError
	}
	defer c.Close()

	res, existed, err := submitRollout(c, *queue, decision.DeploymentID, temporalwf.RolloutRequest{
		Change:       ch,
		Devices:      fab.NodeNames(),
		Canary:       *canary,
		MaxRetries:   1,
		VerifyWindow: *window,
	}, *wait)
	if existed {
		record.Notes = append(record.Notes, "a deployment with this identity already existed; nothing was started")
	}
	record.WorkflowID = res.WorkflowID
	record.RunID = res.RunID
	applied := res.Applied
	record.Applied = &applied
	switch {
	case err != nil:
		record.Outcome = "failed"
		record.Notes = append(record.Notes, err.Error())
	case len(res.Failures) > 0:
		record.Outcome = "failed"
		record.Notes = append(record.Notes, res.Failures...)
	case res.Skipped:
		record.Outcome = "skipped"
	default:
		record.Outcome = "applied"
	}
	report(record, *asJSON)
	if !*asJSON {
		fmt.Print(res.Summary())
	}
	if record.Outcome == "failed" {
		return exitVerify
	}
	return exitOK
}

// deploymentRecord is what the entry point reports: enough to reconstruct the deployment after the
// logs are gone.
type deploymentRecord struct {
	Repository   string                   `json:"repository"`
	Commit       string                   `json:"commit"`
	PullRequest  int                      `json:"pullRequest,omitempty"`
	Revision     string                   `json:"artifactRevision"`
	Artifacts    []deploy.ArtifactSummary `json:"artifacts"`
	ChangeID     string                   `json:"changeId"`
	DeploymentID string                   `json:"deploymentId"`
	WorkflowID   string                   `json:"workflowId,omitempty"`
	RunID        string                   `json:"runId,omitempty"`
	Applied      *bool                    `json:"applied,omitempty"`
	Outcome      string                   `json:"outcome"`
	Notes        []string                 `json:"notes,omitempty"`
}

func report(r deploymentRecord, asJSON bool) {
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(r)
		return
	}
	fmt.Printf("deployment %s\n", r.DeploymentID)
	fmt.Printf("  repository %s\n", r.Repository)
	fmt.Printf("  commit     %s\n", r.Commit)
	if r.PullRequest != 0 {
		fmt.Printf("  pull req   #%d\n", r.PullRequest)
	}
	fmt.Printf("  revision   %s\n", r.Revision)
	for _, a := range r.Artifacts {
		fmt.Printf("  artifact   %-4s %d line(s) sha256 %s\n", a.Device, a.Lines, a.SHA256[:12])
	}
	fmt.Printf("  change     %s\n", r.ChangeID)
	if r.WorkflowID != "" {
		fmt.Printf("  workflow   %s run %s\n", r.WorkflowID, r.RunID)
	}
	fmt.Printf("  outcome    %s\n", r.Outcome)
	for _, n := range r.Notes {
		fmt.Printf("  note       %s\n", n)
	}
}

// webhookSecret reads the shared secret from a file or the environment. It is never a flag value:
// a secret on a command line ends up in the process list.
func webhookSecret(path string) ([]byte, error) {
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read secret %s: %w", path, err)
		}
		return []byte(strings.TrimSpace(string(b))), nil
	}
	if env := os.Getenv("VDC_WEBHOOK_SECRET"); env != "" {
		return []byte(env), nil
	}
	return nil, fmt.Errorf("no webhook secret: pass --secret-file or set VDC_WEBHOOK_SECRET")
}

// treeCommit is the commit the working tree is at, which is what the artifacts on disk come from.
func treeCommit() (string, error) {
	out, err := exec.Command("git", "rev-parse", "HEAD").Output()
	if err != nil {
		return "", fmt.Errorf("cannot read the working tree's commit (is this a git checkout?): %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// baselineDrift reports devices that do not match the intended state the deployment starts from.
func baselineDrift(devs []devices.Device, intendedDir string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var out []string
	for _, d := range devs {
		want, err := drift.Load(intendedDir, d.Name())
		if err != nil {
			out = append(out, fmt.Sprintf("%s: no intended state to compare against (%v)", d.Name(), err))
			continue
		}
		running, err := d.Snapshot(ctx)
		if err != nil {
			out = append(out, fmt.Sprintf("%s: cannot read the device (%v)", d.Name(), err))
			continue
		}
		for _, diff := range drift.Differences(want, running) {
			out = append(out, fmt.Sprintf("%s: %s", d.Name(), diff))
		}
	}
	return out
}
