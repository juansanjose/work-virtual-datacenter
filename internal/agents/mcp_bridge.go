package agents

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

type scopedBridge struct {
	Name, Route, Identity string
	Tools                 []any
	Fields                []string
	Timeout               time.Duration
}
type bridgeCapability struct {
	ID     string `json:"id"`
	Token  string `json:"token"`
	Socket string `json:"socket"`
}

func serveScopedMCP(ctx context.Context, config string, spec scopedBridge, in io.Reader, out io.Writer) error {
	b, err := os.ReadFile(config)
	if err != nil {
		return err
	}
	var cap bridgeCapability
	if err = json.Unmarshal(b, &cap); err != nil {
		return err
	}
	if !ValidID(cap.ID) || cap.Token == "" || cap.Socket == "" {
		return fmt.Errorf("incomplete scoped capability")
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", cap.Socket)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: spec.Timeout}
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	encoder := json.NewEncoder(out)
	for scanner.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err = json.Unmarshal(scanner.Bytes(), &req); err != nil {
			return err
		}
		if len(req.ID) == 0 {
			continue
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": spec.Name, "version": "0.1.0"}, "instructions": "Capabilities are scoped to one approved task/head. No operator approvals, merge or shared-lab deployment tools are available."}
		case "ping":
			result = map[string]any{}
		case "tools/list":
			result = map[string]any{"tools": spec.Tools}
		case "tools/call":
			var params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			if err = json.Unmarshal(req.Params, &params); err != nil {
				return err
			}
			body := map[string]any{spec.Identity: cap.ID, "tool": params.Name}
			for _, field := range spec.Fields {
				if value, ok := params.Arguments[field]; ok {
					body[field] = value
				}
			}
			data, _ := json.Marshal(body)
			request, e := http.NewRequestWithContext(ctx, "POST", "http://executor"+spec.Route, strings.NewReader(string(data)))
			if e != nil {
				return e
			}
			request.Header.Set("Authorization", "Bearer "+cap.Token)
			request.Header.Set("Content-Type", "application/json")
			response, e := client.Do(request)
			failed := e != nil
			var content []byte
			if e == nil {
				content, e = io.ReadAll(io.LimitReader(response.Body, 1<<20))
				response.Body.Close()
				failed = response.StatusCode != 200 || e != nil
			}
			if e != nil {
				content = []byte(e.Error())
			}
			result = map[string]any{"isError": failed, "content": []any{map[string]string{"type": "text", "text": string(content)}}}
		default:
			result = map[string]any{}
		}
		if err = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}); err != nil {
			return err
		}
	}
	return scanner.Err()
}
