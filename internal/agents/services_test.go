package agents

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestJobHealthKeepsFailedTargetsAndOldestFreshness(t *testing.T) {
	s := testStore(t)
	old := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	newer := old.Add(30 * time.Second)
	var reversed atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rows := []any{map[string]any{"metric": map[string]string{"job": "node", "instance": "node-a"}, "value": []any{old.Unix(), "0"}}, map[string]any{"metric": map[string]string{"job": "node", "instance": "node-b"}, "value": []any{newer.Unix(), "1"}}}
		if reversed.Load() {
			rows[0], rows[1] = rows[1], rows[0]
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"result": rows}})
	}))
	defer server.Close()
	for _, order := range []bool{false, true} {
		reversed.Store(order)
		sampleLab(context.Background(), s, server.URL)
		var result Observation
		if err := s.Get("observations", "lab-node", &result); err != nil {
			t.Fatal(err)
		}
		if result.Status != "failed" || !result.Observed.Equal(old) || !strings.Contains(result.Detail, "2 targets; failed=1") || !strings.Contains(result.Detail, "node-a, node-b") {
			t.Fatalf("target health overwritten (reversed=%t): %+v", order, result)
		}
	}
}
