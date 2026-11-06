package agents

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUncertainChildRetainsCapacityAndBudget(t *testing.T) {
	s, parent, _ := researchFixture(t, true)
	job, err := s.createResearch(parent, "first", "question", []string{"file.go"}, "source")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.researchFailure(job.ID, "Docker transport lost", false); err != nil {
		t.Fatal(err)
	}
	var child Agent
	if err = s.Get("agents", job.ID, &child); err != nil {
		t.Fatal(err)
	}
	if child.Status != "unresolved" {
		t.Fatalf("uncertain child declared terminated: %+v", child)
	}
	if _, err = s.createResearch(parent, "second", "question", []string{"file.go"}, "source"); err == nil {
		t.Fatal("another child launched while termination unknown")
	}
	budget, err := s.Budget(time.Now().UTC().Format("2006-01-02"))
	if err != nil || budget.Categories["research"].ReservedUSD != researchAllowanceUSD {
		t.Fatalf("uncertain budget released: %+v %v", budget, err)
	}
	if err = s.researchFailure(job.ID, "Exact stopped container proven", true); err != nil {
		t.Fatal(err)
	}
	if _, err = s.createResearch(parent, "second", "question", []string{"file.go"}, "source"); err != nil {
		t.Fatalf("confirmed termination did not free child lease: %v", err)
	}
}

func TestResearchTerminationRequiresPositiveExactEvidence(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.json")
	script := "#!/bin/sh\nif [ -n \"$VDC_TEST_DOCKER_ERROR\" ]; then exit 1; fi\nif [ \"$1\" = inspect ]; then cat \"$VDC_TEST_DOCKER_STATE\"; else exit 1; fi\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("VDC_TEST_DOCKER_STATE", state)
	job := ResearchJob{ID: "child-test", TaskID: "task"}
	cfg := ExecutorConfig{Image: "image@sha256:test"}
	write := func(status string, running bool, pid int, identity string) {
		rows := []any{map[string]any{"State": map[string]any{"Status": status, "Running": running, "Pid": pid}, "Config": map[string]any{"Image": cfg.Image, "Labels": map[string]string{"vdc.child": identity, "vdc.task": job.TaskID}}}}
		b, _ := json.Marshal(rows)
		if err := os.WriteFile(state, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("running", true, 123, job.ID)
	if stopped, err := researchTermination(context.Background(), cfg, job, true); err != nil || stopped {
		t.Fatalf("failed kill proved termination: %t %v", stopped, err)
	}
	t.Setenv("VDC_TEST_DOCKER_ERROR", "1")
	if stopped, err := researchTermination(context.Background(), cfg, job, false); err == nil || stopped {
		t.Fatal("Docker transport failure proved termination")
	}
	t.Setenv("VDC_TEST_DOCKER_ERROR", "")
	write("exited", false, 0, "other-child")
	if stopped, err := researchTermination(context.Background(), cfg, job, false); err == nil || stopped {
		t.Fatal("wrong container identity accepted")
	}
	write("exited", false, 0, job.ID)
	if stopped, err := researchTermination(context.Background(), cfg, job, false); err != nil || !stopped {
		t.Fatalf("exact stopped container refused: %t %v", stopped, err)
	}
}
