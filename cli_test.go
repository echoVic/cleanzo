package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func stubCLIDeps(cleanCalls *[]struct {
	ids    []string
	dryRun bool
	source string
}) cliDeps {
	return cliDeps{
		version: func() string { return "0.9.9" },
		status: func(context.Context) (cliStatusPayload, error) {
			return cliStatusPayload{
				Version: "0.9.9",
				OS:      runtime.GOOS,
				Arch:    runtime.GOARCH,
				Disk:    DiskStat{Total: 500 * gb, Used: 300 * gb, Free: 200 * gb},
				Sample: StatusSample{
					CPU:    CPUStatus{Usage: 18.5},
					Memory: MemoryStatus{Total: 32 * uint64(gb), Used: 16 * uint64(gb), Pressure: 1},
				},
				Awake: AwakeState{Supported: true, Active: true},
				At:    1700000000,
			}, nil
		},
		scanJunk: func(_ context.Context, safeOnly bool) (cliJunkPayload, error) {
			items := []cliJunkRow{
				{ID: "dev.npm", Group: "dev", Name: "npm cache", Size: 200 * 1024 * 1024, Default: true, Recovery: "download"},
			}
			if !safeOnly {
				items = append(items, cliJunkRow{ID: "sys.trash", Group: "system", Name: "Trash", Size: 100 * 1024 * 1024, Trash: true, Recovery: "gone"})
			}
			return cliJunkPayload{SafeOnly: safeOnly, TotalBytes: 300 * 1024 * 1024, SafeBytes: 200 * 1024 * 1024, Items: items, At: 1700000000}, nil
		},
		scanAI: func(_ context.Context, toolID string, includeModels bool) (cliAIPayload, error) {
			tools := []AITool{{ID: "opencode", Name: "OpenCode", Installed: true, Size: 50 * 1024 * 1024}}
			if toolID != "" {
				tools = []AITool{{ID: toolID, Name: toolID, Installed: true, Size: 10 * 1024 * 1024}}
			}
			var models *AIModelsResult
			if includeModels {
				models = &AIModelsResult{
					Sources: []AIModelSource{{
						ID:        "ollama",
						Name:      "Ollama",
						Installed: true,
						Size:      1024,
						Models:    []AIModelEntry{{Name: "qwen", Size: 1024}},
					}},
				}
			}
			return cliAIPayload{Tools: tools, TotalBytes: tools[0].Size, Models: models, At: 1700000000}, nil
		},
		aiRunning: func(context.Context) (ClaudeRunning, error) {
			return ClaudeRunning{
				Sessions: []ClaudeSession{{
					ID: "S1", Pid: 100, Project: "demo", Status: "busy",
					Commands: []ClaudeProc{{Pid: 101, Command: "npx @modelcontextprotocol/server-filesystem", MCP: true}},
				}},
				At: 1700000000,
			}, nil
		},
		cleanSafe: func(_ context.Context, ids []string, dryRun bool, source string) (cliCleanPayload, error) {
			if cleanCalls != nil {
				*cleanCalls = append(*cleanCalls, struct {
					ids    []string
					dryRun bool
					source string
				}{ids: slices.Clone(ids), dryRun: dryRun, source: source})
			}
			return cliCleanPayload{
				DryRun:       dryRun,
				SafeOnly:     true,
				PlannedBytes: 4096,
				Rows:         []SafeSpaceRow{{ID: "dev.npm", Name: "npm", Size: 4096, Recovery: "download"}},
				Results:      []CleanResult{},
			}, nil
		},
	}
}

func TestCLIIgnoresEmptyAndGUIArgs(t *testing.T) {
	deps := stubCLIDeps(nil)
	for _, args := range [][]string{nil, {}, {"-psn_0_12345"}, {"--smoke=/tmp/out"}} {
		var out, errBuf bytes.Buffer
		code, handled := runCLIWith(args, strings.NewReader(""), &out, &errBuf, deps)
		if handled || code != 0 || out.Len() != 0 || errBuf.Len() != 0 {
			t.Fatalf("args=%v: got code=%d handled=%v out=%q err=%q", args, code, handled, out.String(), errBuf.String())
		}
	}
}

func TestCLIVersionHelpAndReadCommands(t *testing.T) {
	deps := stubCLIDeps(nil)

	var out, errBuf bytes.Buffer
	code, handled := runCLIWith([]string{"version"}, strings.NewReader(""), &out, &errBuf, deps)
	if !handled || code != 0 || strings.TrimSpace(out.String()) != "0.9.9" {
		t.Fatalf("version: code=%d handled=%v out=%q", code, handled, out.String())
	}

	out.Reset()
	code, handled = runCLIWith([]string{"help"}, strings.NewReader(""), &out, &errBuf, deps)
	if !handled || code != 0 || !strings.Contains(out.String(), "cleanzo clean") {
		t.Fatalf("help: code=%d handled=%v out=%q", code, handled, out.String())
	}

	out.Reset()
	code, handled = runCLIWith([]string{"status", "--json"}, strings.NewReader(""), &out, &errBuf, deps)
	if !handled || code != 0 {
		t.Fatalf("status: code=%d err=%s", code, errBuf.String())
	}
	var st cliStatusPayload
	if err := json.Unmarshal(out.Bytes(), &st); err != nil || !st.Awake.Active {
		t.Fatalf("status json: %v / %s", err, out.String())
	}

	out.Reset()
	code, _ = runCLIWith([]string{"scan", "--safe-only", "--json"}, strings.NewReader(""), &out, &errBuf, deps)
	if code != 0 {
		t.Fatalf("scan: code=%d", code)
	}
	var scanRes cliJunkPayload
	if err := json.Unmarshal(out.Bytes(), &scanRes); err != nil || !scanRes.SafeOnly || len(scanRes.Items) != 1 {
		t.Fatalf("scan json: %v / %s", err, out.String())
	}

	out.Reset()
	code, _ = runCLIWith([]string{"ai", "scan", "--tool", "claude", "--models", "--json"}, strings.NewReader(""), &out, &errBuf, deps)
	if code != 0 {
		t.Fatalf("ai scan: code=%d", code)
	}
	var aiRes cliAIPayload
	if err := json.Unmarshal(out.Bytes(), &aiRes); err != nil || len(aiRes.Tools) != 1 || aiRes.Models == nil {
		t.Fatalf("ai scan json: %v / %s", err, out.String())
	}

	out.Reset()
	code, _ = runCLIWith([]string{"ai", "running"}, strings.NewReader(""), &out, &errBuf, deps)
	if code != 0 || !strings.Contains(out.String(), "[MCP]") {
		t.Fatalf("ai running: code=%d out=%q", code, out.String())
	}
}

func TestCLICleanSafetyGuards(t *testing.T) {
	var calls []struct {
		ids    []string
		dryRun bool
		source string
	}
	deps := stubCLIDeps(&calls)

	// Default is always dry-run.
	var out, errBuf bytes.Buffer
	code, handled := runCLIWith([]string{"clean", "--safe", "--json"}, strings.NewReader(""), &out, &errBuf, deps)
	if !handled || code != 0 || len(calls) != 1 || !calls[0].dryRun {
		t.Fatalf("clean --safe: code=%d calls=%+v err=%s", code, calls, errBuf.String())
	}

	// Passing --yes without --safe must fail with exit code 2 without invoking cleanSafe.
	out.Reset()
	errBuf.Reset()
	code, handled = runCLIWith([]string{"clean", "--yes"}, strings.NewReader(""), &out, &errBuf, deps)
	if !handled || code != 2 || len(calls) != 1 || !strings.Contains(errBuf.String(), "--safe") {
		t.Fatalf("clean --yes without --safe: code=%d calls=%+v err=%s", code, calls, errBuf.String())
	}

	// Passing --dry-run overrides --yes so nothing is deleted.
	out.Reset()
	errBuf.Reset()
	code, _ = runCLIWith([]string{"clean", "--safe", "--yes", "--dry-run"}, strings.NewReader(""), &out, &errBuf, deps)
	if code != 0 || len(calls) != 2 || !calls[1].dryRun {
		t.Fatalf("clean --safe --yes --dry-run: code=%d calls=%+v", code, calls)
	}

	// Only --safe --yes (without --dry-run) executes deletion.
	out.Reset()
	errBuf.Reset()
	code, _ = runCLIWith([]string{"clean", "--safe", "--yes", "--id", "dev.npm", "--json"}, strings.NewReader(""), &out, &errBuf, deps)
	if code != 0 || len(calls) != 3 || calls[2].dryRun || calls[2].source != "cli" || !slices.Equal(calls[2].ids, []string{"dev.npm"}) {
		t.Fatalf("clean --safe --yes: code=%d calls=%+v err=%s", code, calls, errBuf.String())
	}
}

func TestCLIDefaultCleanSafeDryRunAndRealExecution(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin SafeSpace fixture")
	}
	env := testEnv(t)
	home := env.home
	npmFile := filepath.Join(home, ".npm/_cacache/x")
	trashFile := filepath.Join(home, ".Trash/old")
	writeFile(t, npmFile, 128_000)
	writeFile(t, trashFile, 64_000)

	deps := defaultCLIDeps()
	// Dry run leaves files intact.
	res, err := deps.cleanSafe(context.Background(), nil, true, "cli")
	if err != nil {
		t.Fatal(err)
	}
	if !res.DryRun || !exists(npmFile) || !exists(trashFile) || res.PlannedBytes == 0 {
		t.Fatalf("dry run unexpected: %+v exists(npm)=%v", res, exists(npmFile))
	}

	// Attempting to target non-safe sys.trash removes nothing.
	res, err = deps.cleanSafe(context.Background(), []string{"sys.trash"}, false, "cli")
	if err != nil || len(res.Rows) != 0 || !exists(trashFile) {
		t.Fatalf("non-safe filter failed: %+v err=%v", res, err)
	}

	// Cleaning SafeSpace with dryRun=false deletes only SafeSpace and records "cli".
	res, err = deps.cleanSafe(context.Background(), []string{"dev.npm"}, false, "cli")
	if err != nil {
		t.Fatal(err)
	}
	if res.DryRun || res.FreedBytes == 0 || exists(npmFile) || !exists(trashFile) {
		t.Fatalf("real clean unexpected: %+v npm=%v trash=%v", res, exists(npmFile), exists(trashFile))
	}
	history := (Cleaner{}).CleanHistory()
	if len(history) == 0 || history[0].Source != "cli" {
		t.Fatalf("clean history = %+v", history)
	}
}
