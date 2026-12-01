package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestMCPServerSessionAndTools(t *testing.T) {
	var cleanCalls []struct {
		ids    []string
		dryRun bool
		source string
	}
	deps := stubCLIDeps(&cleanCalls)

	requests := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"cleanzo_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"cleanzo_scan_junk","arguments":{"safe_only":true}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"cleanzo_scan_ai_space","arguments":{"tool":"claude","include_models":true}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"cleanzo_ai_running","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"cleanzo_clean_safe","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"cleanzo_clean_safe","arguments":{"dry_run":false,"ids":["dev.npm"]}}}`,
		`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"cleanzo_unknown","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":11,"method":"unknown/method"}`,
		`{not-valid-json`,
	}

	var out bytes.Buffer
	if err := serveMCP(context.Background(), strings.NewReader(strings.Join(requests, "\n")+"\n"), &out, deps); err != nil {
		t.Fatalf("serveMCP: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	// 12 requests expect responses (notifications/initialized has no id so no reply).
	if len(lines) != 12 {
		t.Fatalf("got %d responses, want 12:\n%s", len(lines), out.String())
	}

	parse := func(line string) jsonRPCResponse {
		var r jsonRPCResponse
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("unmarshal response %q: %v", line, err)
		}
		return r
	}

	// id=1 initialize
	r1 := parse(lines[0])
	res1, _ := r1.Result.(map[string]any)
	if r1.Error != nil || res1["protocolVersion"] != mcpProtocolVersion {
		t.Fatalf("initialize = %+v", r1)
	}

	// id=2 ping
	if r2 := parse(lines[1]); r2.Error != nil || string(r2.ID) != "2" {
		t.Fatalf("ping = %+v", r2)
	}

	// id=3 tools/list
	r3 := parse(lines[2])
	toolsRaw, _ := json.Marshal(r3.Result)
	if !strings.Contains(string(toolsRaw), "cleanzo_clean_safe") ||
		!strings.Contains(string(toolsRaw), "cleanzo_scan_ai_space") ||
		!strings.Contains(string(toolsRaw), "cleanzo_ai_running") {
		t.Fatalf("tools/list missing expected tools: %s", toolsRaw)
	}

	// id=4..9 tool calls succeed cleanly
	for idx := 3; idx <= 8; idx++ {
		resp := parse(lines[idx])
		if resp.Error != nil {
			t.Fatalf("line %d unexpected rpc error: %+v", idx, resp.Error)
		}
	}

	// id=8 cleanzo_clean_safe defaulted to dryRun=true, id=9 ran with dryRun=false & source="mcp"
	if len(cleanCalls) != 2 || !cleanCalls[0].dryRun || cleanCalls[1].dryRun || cleanCalls[1].source != "mcp" {
		t.Fatalf("cleanCalls = %+v", cleanCalls)
	}

	// id=10 unknown tool -> -32602
	if r10 := parse(lines[9]); r10.Error == nil || r10.Error.Code != -32602 {
		t.Fatalf("unknown tool = %+v", r10)
	}
	// id=11 unknown method -> -32601
	if r11 := parse(lines[10]); r11.Error == nil || r11.Error.Code != -32601 {
		t.Fatalf("unknown method = %+v", r11)
	}
	// malformed json -> -32700
	if r12 := parse(lines[11]); r12.Error == nil || r12.Error.Code != -32700 {
		t.Fatalf("malformed json = %+v", r12)
	}
}

func TestMCPToolErrorReturnsIsError(t *testing.T) {
	deps := stubCLIDeps(nil)
	deps.status = func(context.Context) (cliStatusPayload, error) {
		return cliStatusPayload{}, errors.New("disk offline")
	}
	req := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"cleanzo_status","arguments":{}}}` + "\n"
	var out bytes.Buffer
	if err := serveMCP(context.Background(), strings.NewReader(req), &out, deps); err != nil {
		t.Fatalf("serveMCP: %v", err)
	}
	var resp struct {
		Error  *jsonRPCError `json:"error"`
		Result mcpCallResult `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Error != nil || !resp.Result.IsError || len(resp.Result.Content) == 0 || !strings.Contains(resp.Result.Content[0].Text, "disk offline") {
		t.Fatalf("expected isError tool result with 'disk offline', got %+v", resp)
	}
}
