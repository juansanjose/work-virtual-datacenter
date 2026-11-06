package agents

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDeploymentApprovalIsExactAndSeparate(t *testing.T) {
	s := testStore(t)
	now := time.Now().UTC()
	job := task("merged-helper", "go")
	approve(t, s, job)
	d := Deployment{ID: "deploy-helper", TaskID: job.ID, Commit: strings.Repeat("a", 40), Artifact: "sha256:" + strings.Repeat("b", 64), Action: "deploy", Targets: []string{"lab-vm-1", "lab-vm-2"}, Expires: now.Add(time.Hour)}
	if err := s.ProposeDeployment(d, "console", now); err != nil {
		t.Fatal(err)
	}
	if d.AuthorizesDeployment(d.Commit, d.Artifact, d.Action, d.Targets, now) {
		t.Fatal("task approval authorized deployment")
	}
	changed := d
	changed.Targets = []string{"shared-prod"}
	if err := s.ProposeDeployment(changed, "console", now); err == nil {
		t.Fatal("changed targets reused immutable ID")
	}
	if err := s.ApproveDeployment(d.ID, changed.Digest(), "operator", now); err == nil {
		t.Fatal("stale approval accepted")
	}
	if err := s.ApproveDeployment(d.ID, d.Digest(), "operator", now); err != nil {
		t.Fatal(err)
	}
	if err := s.Get("deployments", d.ID, &d); err != nil {
		t.Fatal(err)
	}
	if !d.AuthorizesDeployment(d.Commit, d.Artifact, d.Action, []string{"lab-vm-2", "lab-vm-1"}, now) {
		t.Fatal("exact authorized operation refused")
	}
	for _, actual := range []Deployment{
		{Commit: strings.Repeat("c", 40), Artifact: d.Artifact, Action: d.Action, Targets: d.Targets},
		{Commit: d.Commit, Artifact: "sha256:" + strings.Repeat("c", 64), Action: d.Action, Targets: d.Targets},
		{Commit: d.Commit, Artifact: d.Artifact, Action: "rollback", Targets: d.Targets},
		{Commit: d.Commit, Artifact: d.Artifact, Action: d.Action, Targets: []string{"lab-vm-1"}},
	} {
		if d.AuthorizesDeployment(actual.Commit, actual.Artifact, actual.Action, actual.Targets, now) {
			t.Fatalf("changed operation authorized: %+v", actual)
		}
	}
	if d.AuthorizesDeployment(d.Commit, d.Artifact, d.Action, d.Targets, now.Add(2*time.Hour)) {
		t.Fatal("expired authorization accepted")
	}
}

func TestDeploymentApprovalRequiresOperator(t *testing.T) {
	s := testStore(t)
	now := time.Now().UTC()
	job := task("deployment-api", "go")
	approve(t, s, job)
	d := Deployment{ID: "deployment-api", TaskID: job.ID, Commit: strings.Repeat("a", 40), Artifact: "sha256:" + strings.Repeat("b", 64), Action: "deploy", Targets: []string{"lab-only"}, Expires: now.Add(time.Hour)}
	if err := s.ProposeDeployment(d, "console", now); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: s, Now: func() time.Time { return now }, Principals: []Principal{{Name: "console", Token: "console", Role: "coordinator"}, {Name: "worker", Token: "worker", Role: "worker"}, {Name: "operator", Token: "operator", Role: "operator"}}}
	for _, actor := range []string{"console", "worker", "operator"} {
		r := httptest.NewRequest("POST", "/v1/deployments/"+d.ID+"/approve", strings.NewReader(fmt.Sprintf(`{"digest":%q}`, d.Digest())))
		r.Header.Set("Authorization", "Bearer "+actor)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		want := 403
		if actor == "operator" {
			want = 200
		}
		if w.Code != want {
			t.Fatalf("%s: got %d: %s", actor, w.Code, w.Body)
		}
	}
}
