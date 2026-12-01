package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

const mcpProtocolVersion = "2024-11-05"

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type mcpTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpCallResult struct {
	Content []mcpTextContent `json:"content"`
	IsError bool             `json:"isError,omitempty"`
}

func mcpToolCatalog() []mcpToolSpec {
	return []mcpToolSpec{
		{
			Name:        "cleanzo_status",
			Description: "Read current disk space, memory pressure, CPU load, and macOS keep-awake status (read-only).",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{},
				"additionalProperties": false,
			},
		},
		{
			Name:        "cleanzo_scan_junk",
			Description: "Scan system caches, developer caches, container build caches, simulators, and trashable junk (read-only).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"safe_only": map[string]any{
						"type":        "boolean",
						"description": "When true, only measure SafeSpace default-safe caches and logs.",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "cleanzo_scan_ai_space",
			Description: "Scan AI coding tool storage (Claude Code, Codex, ZCode, OpenCode, Antigravity CLI, Trae), agent git worktrees, and local AI models (read-only).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tool": map[string]any{
						"type":        "string",
						"description": "Optional AI tool ID to filter (e.g. claude, codex, zcode, opencode, agy, trae).",
					},
					"include_models": map[string]any{
						"type":        "boolean",
						"description": "When true, also scan local AI model weights (Ollama, LM Studio, Hugging Face, llama.cpp, Jan, ComfyUI).",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "cleanzo_ai_running",
			Description: "Inspect open Claude Code sessions, orphaned background processes left by closed sessions, and running MCP server processes (read-only).",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{},
				"additionalProperties": false,
			},
		},
		{
			Name:        "cleanzo_clean_safe",
			Description: "Preview or execute cleanup of Cleanzo SafeSpace default-safe caches and logs ONLY. Defaults to dry_run=true; set dry_run=false only after explicit user confirmation.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dry_run": map[string]any{
						"type":        "boolean",
						"description": "Preview without deleting files (defaults to true).",
					},
					"ids": map[string]any{
						"type":        "array",
						"description": "Optional list of SafeSpace rule IDs to restrict cleanup to.",
						"items":       map[string]any{"type": "string"},
					},
				},
				"additionalProperties": false,
			},
		},
	}
}

func serveMCP(ctx context.Context, r io.Reader, w io.Writer, deps cliDeps) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(w)

	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req jsonRPCRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &jsonRPCError{Code: -32700, Message: "parse error"},
			})
			continue
		}
		// Notifications have no id and expect no response.
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}
		resp := handleMCPRequest(ctx, req, deps)
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func handleMCPRequest(ctx context.Context, req jsonRPCRequest, deps cliDeps) jsonRPCResponse {
	resp := jsonRPCResponse{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": mcpProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{
				"name":    "cleanzo",
				"version": deps.version(),
			},
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": mcpToolCatalog()}
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
			resp.Error = &jsonRPCError{Code: -32602, Message: "invalid params"}
			return resp
		}
		res, rpcErr := callMCPTool(ctx, params.Name, params.Arguments, deps)
		if rpcErr != nil {
			resp.Error = rpcErr
			return resp
		}
		resp.Result = res
	default:
		resp.Error = &jsonRPCError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)}
	}
	return resp
}

func mcpJSONTextResult(v any, err error) mcpCallResult {
	if err != nil {
		return mcpCallResult{
			IsError: true,
			Content: []mcpTextContent{{Type: "text", Text: err.Error()}},
		}
	}
	raw, mErr := json.MarshalIndent(v, "", "  ")
	if mErr != nil {
		return mcpCallResult{
			IsError: true,
			Content: []mcpTextContent{{Type: "text", Text: mErr.Error()}},
		}
	}
	return mcpCallResult{
		Content: []mcpTextContent{{Type: "text", Text: string(raw)}},
	}
}

func callMCPTool(ctx context.Context, name string, rawArgs json.RawMessage, deps cliDeps) (mcpCallResult, *jsonRPCError) {
	if len(rawArgs) == 0 {
		rawArgs = json.RawMessage("{}")
	}
	switch name {
	case "cleanzo_status":
		v, err := deps.status(ctx)
		return mcpJSONTextResult(v, err), nil
	case "cleanzo_scan_junk":
		var args struct {
			SafeOnly bool `json:"safe_only"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return mcpCallResult{}, &jsonRPCError{Code: -32602, Message: "invalid arguments"}
		}
		v, err := deps.scanJunk(ctx, args.SafeOnly)
		return mcpJSONTextResult(v, err), nil
	case "cleanzo_scan_ai_space":
		var args struct {
			Tool          string `json:"tool"`
			IncludeModels bool   `json:"include_models"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return mcpCallResult{}, &jsonRPCError{Code: -32602, Message: "invalid arguments"}
		}
		v, err := deps.scanAI(ctx, args.Tool, args.IncludeModels)
		return mcpJSONTextResult(v, err), nil
	case "cleanzo_ai_running":
		v, err := deps.aiRunning(ctx)
		return mcpJSONTextResult(v, err), nil
	case "cleanzo_clean_safe":
		var args struct {
			DryRun *bool    `json:"dry_run"`
			IDs    []string `json:"ids"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return mcpCallResult{}, &jsonRPCError{Code: -32602, Message: "invalid arguments"}
		}
		dryRun := true
		if args.DryRun != nil {
			dryRun = *args.DryRun
		}
		v, err := deps.cleanSafe(ctx, args.IDs, dryRun, "mcp")
		return mcpJSONTextResult(v, err), nil
	default:
		return mcpCallResult{}, &jsonRPCError{Code: -32602, Message: fmt.Sprintf("unknown tool: %s", name)}
	}
}
