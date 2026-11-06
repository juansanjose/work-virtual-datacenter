package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/nats-io/nats.go"
)

func observe(s *Store, id, source, status, detail string, at time.Time) {
	o := Observation{ID: id, Source: source, Status: status, Detail: detail, Observed: at.UTC()}
	if err := s.Put(NewID(), "observations", id, "reconciler", o); err != nil {
		fmt.Printf("observation %s persistence failed: %v\n", id, err)
	}
}

// RunServices treats notifications as hints: persisted events remain authoritative.
func RunServices(ctx context.Context, s *Store, scheduler *Scheduler, natsURL, prometheus string) {
	var nc *nats.Conn
	if natsURL != "" {
		var err error
		nc, err = nats.Connect(natsURL, nats.Timeout(3*time.Second), nats.RetryOnFailedConnect(true), nats.MaxReconnects(-1))
		if err != nil {
			observe(s, "nats", "nats", "unknown", err.Error(), time.Now())
		} else {
			defer nc.Close()
		}
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	var after int64
	for {
		if err := s.RunSchedules(time.Now()); err != nil {
			observe(s, "standing-checks", "go-control-plane", "blocked", err.Error(), time.Now())
		}
		if err := scheduler.Tick(ctx); err != nil {
			observe(s, "scheduler", "go-control-plane", "blocked", err.Error(), time.Now())
		} else {
			status, detail := "healthy", "dispatch enabled"
			if !scheduler.Enabled {
				status = "disabled"
				detail = "dispatch disabled until runtime/model validation"
			}
			observe(s, "scheduler", "go-control-plane", status, detail, time.Now())
		}
		if scheduler.Temporal != nil {
			_, err := scheduler.Temporal.CheckHealth(ctx, nil)
			status, detail := "healthy", "Temporal reachable"
			if err != nil {
				status = "unknown"
				detail = err.Error()
			}
			observe(s, "temporal", "temporal", status, detail, time.Now())
		}
		if nc != nil {
			status := "healthy"
			if !nc.IsConnected() {
				status = "unknown"
			}
			observe(s, "nats", "nats", status, nc.Status().String(), time.Now())
			if nc.IsConnected() {
				events, err := s.Events(after)
				if err == nil {
					for _, e := range events {
						data, _ := json.Marshal(e)
						if err = nc.Publish("vdc.agents.events", data); err != nil {
							break
						}
						after = e.Sequence
					}
				}
			}
		}
		if prometheus != "" {
			sampleLab(ctx, s, prometheus)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func sampleLab(ctx context.Context, s *Store, base string) {
	request, err := http.NewRequestWithContext(ctx, "GET", base+"/api/v1/query?query="+url.QueryEscape(`up{job=~"node|pve|gpu|tokens"}`), nil)
	if err != nil {
		observe(s, "lab-monitoring", "prometheus", "unknown", err.Error(), time.Now())
		return
	}
	h := &http.Client{Timeout: 5 * time.Second}
	res, err := h.Do(request)
	if err != nil {
		observe(s, "lab-monitoring", "prometheus", "unknown", err.Error(), time.Now())
		return
	}
	defer res.Body.Close()
	var data struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Value  []json.RawMessage `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if res.StatusCode != 200 {
		observe(s, "lab-monitoring", "prometheus", "unknown", fmt.Sprintf("HTTP %d", res.StatusCode), time.Now())
		return
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&data); err != nil || data.Status != "success" {
		observe(s, "lab-monitoring", "prometheus", "unknown", "invalid monitoring response", time.Now())
		return
	}
	if len(data.Data.Result) == 0 {
		observe(s, "lab-monitoring", "prometheus", "unknown", "no infrastructure observations returned", time.Now())
		return
	}
	for _, r := range data.Data.Result {
		if len(r.Value) != 2 {
			continue
		}
		job := r.Metric["job"]
		switch job {
		case "node", "pve", "gpu", "tokens":
		default:
			continue
		}
		var stamp float64
		var value string
		if json.Unmarshal(r.Value[0], &stamp) != nil || json.Unmarshal(r.Value[1], &value) != nil {
			continue
		}
		v, err := strconv.ParseFloat(value, 64)
		if err != nil {
			continue
		}
		status := "healthy"
		if v != 1 {
			status = "failed"
		}
		observe(s, "lab-"+job, "prometheus", status, r.Metric["instance"], time.Unix(int64(stamp), 0))
	}
	observe(s, "lab-monitoring", "prometheus", "healthy", "infrastructure observations reconciled", time.Now())
}
