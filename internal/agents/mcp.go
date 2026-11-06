package agents

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
)

// ServeMCP exposes coordination, never operator approval, over newline-delimited stdio.
func ServeMCP(ctx context.Context, c *Client, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 2<<20)
	enc := json.NewEncoder(out)
	for scanner.Scan() {
		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			return fmt.Errorf("invalid MCP frame: %w", err)
		}
		if len(req.ID) == 0 {
			continue
		}
		var result any
		var callErr error
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "vdc-agents", "version": "0.1.0"}, "instructions": "Query team context before planning. Tasks need operator approval before dispatch. This server cannot approve tasks, merge protected changes, or deploy. Herdr Core owns terminals; this API owns workflow facts."}
		case "ping":
			result = map[string]any{}
		case "tools/list":
			result = map[string]any{"tools": []any{
				map[string]any{"name": "fleet_status", "description": "Read fleet, tasks, PRs, budget and timestamped lab health.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}, "annotations": map[string]bool{"readOnlyHint": true}},
				map[string]any{"name": "query", "description": "Read /v1 agents, tasks, messages, prs, usage, observations or events. Filter by team/task_id.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"path": map[string]string{"type": "string"}}, "required": []string{"path"}, "additionalProperties": false}, "annotations": map[string]bool{"readOnlyHint": true}},
				map[string]any{"name": "propose_task", "description": "Create an immutable specification-bound backlog task. Does not approve or execute it.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"task": map[string]string{"type": "object"}}, "required": []string{"task"}, "additionalProperties": false}},
				map[string]any{"name": "send_message", "description": "Record a team/task message with authenticated authorship.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"message": map[string]string{"type": "object"}}, "required": []string{"message"}, "additionalProperties": false}},
				map[string]any{"name": "register_agent", "description": "Register a local Codex session or observable child before execution. Does not approve tasks or launch a worker.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"agent": map[string]string{"type": "object"}}, "required": []string{"agent"}, "additionalProperties": false}},
			}}
		case "tools/call":
			var p struct {
				Name      string `json:"name"`
				Arguments struct {
					Path    string          `json:"path"`
					Task    json.RawMessage `json:"task"`
					Message json.RawMessage `json:"message"`
					Agent   json.RawMessage `json:"agent"`
				} `json:"arguments"`
			}
			if callErr = json.Unmarshal(req.Params, &p); callErr == nil {
				method, path, body := "GET", "/v1/status", []byte(nil)
				switch p.Name {
				case "fleet_status":
				case "query":
					path = p.Arguments.Path
				case "propose_task":
					method = "POST"
					path = "/v1/tasks"
					body = p.Arguments.Task
				case "send_message":
					method = "POST"
					path = "/v1/messages"
					body = p.Arguments.Message
				case "register_agent":
					method = "POST"
					path = "/v1/agents"
					body = p.Arguments.Agent
				default:
					callErr = fmt.Errorf("unknown tool")
				}
				if callErr == nil {
					var data json.RawMessage
					data, callErr = c.Request(ctx, method, path, body)
					if callErr == nil {
						result = map[string]any{"content": []any{map[string]string{"type": "text", "text": string(data)}}}
					}
				}
			}
			if callErr != nil {
				result = map[string]any{"isError": true, "content": []any{map[string]string{"type": "text", "text": callErr.Error()}}}
				callErr = nil
			}
		default:
			callErr = fmt.Errorf("unsupported method %s", req.Method)
		}
		response := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		if callErr != nil {
			response["error"] = map[string]any{"code": -32601, "message": callErr.Error()}
		} else {
			response["result"] = result
		}
		if err := enc.Encode(response); err != nil {
			return err
		}
	}
	return scanner.Err()
}
