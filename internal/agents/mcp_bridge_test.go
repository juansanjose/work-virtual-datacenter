package agents

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMCPConcurrentRead(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	socket := filepath.Join(t.TempDir(), "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tool string `json:"tool"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		if req.Tool == "run_check" {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		json.NewEncoder(w).Encode(map[string]string{"tool": req.Tool})
	})}
	go server.Serve(listener)
	defer server.Close()
	file := filepath.Join(t.TempDir(), "cap.json")
	b, _ := json.Marshal(bridgeCapability{ID: "review-test", Token: "test-capability", Socket: socket})
	if err = os.WriteFile(file, b, 0600); err != nil {
		t.Fatal(err)
	}
	in, send := io.Pipe()
	out, receive := io.Pipe()
	defer in.Close()
	defer send.Close()
	defer out.Close()
	defer receive.Close()
	done := make(chan error, 1)
	go func() {
		done <- serveScopedMCP(ctx, file, scopedBridge{Name: "review", Route: "/review", Identity: "review_id", Timeout: 4 * time.Second}, in, receive)
	}()
	encoder := json.NewEncoder(send)
	call := func(id int, name string) {
		if e := encoder.Encode(map[string]any{"id": id, "method": "tools/call", "params": map[string]any{"name": name, "arguments": map[string]any{}}}); e != nil {
			t.Fatal(e)
		}
	}
	call(1, "run_check")
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("check did not start")
	}
	call(2, "read_file")
	replies := make(chan int, 2)
	go func() {
		decoder := json.NewDecoder(out)
		for range 2 {
			var response struct {
				ID int `json:"id"`
			}
			if decoder.Decode(&response) != nil {
				return
			}
			replies <- response.ID
		}
	}()
	select {
	case id := <-replies:
		if id != 2 {
			t.Fatalf("read blocked behind check: response %d", id)
		}
	case <-ctx.Done():
		t.Fatal("read was blocked behind long validation")
	}
	close(release)
	select {
	case id := <-replies:
		if id != 1 {
			t.Fatalf("check response lost: %d", id)
		}
	case <-ctx.Done():
		t.Fatal("check response missing")
	}
	send.Close()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-ctx.Done():
		t.Fatal("MCP did not exit")
	}
}
