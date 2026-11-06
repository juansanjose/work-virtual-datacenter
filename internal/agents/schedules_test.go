package agents

import (
	"encoding/json"
	"sync"
	"testing"
	"time"
)

func TestStandingChecksRequireApprovalAndDeduplicateAcrossTicks(t *testing.T) {
	s := testStore(t)
	now := time.Date(2026, 11, 6, 20, 0, 0, 0, time.UTC)
	p := Schedule{ID: "go-health", Team: "go", Kind: "health"}
	if err := s.ProposeSchedule(p, "console"); err != nil {
		t.Fatal(err)
	}
	if err := s.RunSchedules(now); err != nil {
		t.Fatal(err)
	}
	rows, _ := s.List("schedule_runs")
	if len(rows) != 0 {
		t.Fatal("unapproved standing policy ran")
	}
	changed := p
	changed.Team = "networking"
	if err := s.ApproveSchedule(p.ID, changed.Digest(), "operator"); err == nil {
		t.Fatal("stale policy approval accepted")
	}
	if err := s.ApproveSchedule(p.ID, p.Digest(), "operator"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.RunSchedules(now); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	rows, _ = s.List("schedule_runs")
	if len(rows) != 1 {
		t.Fatalf("duplicate runs: %d", len(rows))
	}
	messages, _ := s.List("messages")
	if len(messages) != 1 {
		t.Fatalf("duplicate findings messages: %d", len(messages))
	}
	if err := s.RunSchedules(now.Add(14 * time.Minute)); err != nil {
		t.Fatal(err)
	}
	rows, _ = s.List("schedule_runs")
	if len(rows) != 1 {
		t.Fatal("ran before next 15-minute interval")
	}
	if err := s.RunSchedules(now.Add(15 * time.Minute)); err != nil {
		t.Fatal(err)
	}
	rows, _ = s.List("schedule_runs")
	if len(rows) != 2 {
		t.Fatal("next interval did not run")
	}
	if err := s.Put("pause", "settings", "paused", "operator", true); err != nil {
		t.Fatal(err)
	}
	if err := s.RunSchedules(now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	rows, _ = s.List("schedule_runs")
	if len(rows) != 2 {
		t.Fatal("paused checks ran")
	}
	tasks, _ := s.List("tasks")
	if len(tasks) != 0 {
		t.Fatal("read-only check created implementation tasks")
	}
}

func TestDailyDomainReportIsHonestAboutMissingTelemetry(t *testing.T) {
	s := testStore(t)
	now := time.Now().UTC()
	p := Schedule{ID: "slurm-daily", Team: "slurm", Kind: "domain"}
	if err := s.ProposeSchedule(p, "console"); err != nil {
		t.Fatal(err)
	}
	if err := s.ApproveSchedule(p.ID, p.Digest(), "operator"); err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{now, now.Add(time.Minute)} {
		if err := s.RunSchedules(at); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.List("schedule_runs")
	if err != nil || len(rows) != 1 {
		t.Fatalf("runs: %d %v", len(rows), err)
	}
	var report ScheduledRun
	if err = json.Unmarshal(rows[0], &report); err != nil {
		t.Fatal(err)
	}
	if report.Status != "unknown" || len(report.Facts) != 1 {
		t.Fatalf("missing domain telemetry reported healthy: %+v", report)
	}
}
