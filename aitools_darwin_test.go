package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestScanAITools(t *testing.T) {
	aiFixture(t)
	res, err := (Cleaner{}).ScanAITools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	claude := aiTool_(t, res, "claude")
	if !claude.Installed || claude.Running || claude.Size == 0 {
		t.Fatalf("claude = %+v", claude)
	}
	// Sessions are grouped by project, labeled with the project's path.
	sessions := aiPart_(t, claude, "claude.sessions")
	if sessions.Level != aiSensitive || len(sessions.Groups) != 2 {
		t.Fatalf("sessions = %+v", sessions)
	}
	var app, gone AIGroup
	for _, g := range sessions.Groups {
		switch g.Key {
		case "-work-app":
			app = g
		case "-gone":
			gone = g
		}
	}
	if app.Count != 2 || app.Recent != 1 || app.Gone || filepath.Base(app.Label) != "app" {
		t.Fatalf("app group = %+v", app)
	}
	if !gone.Gone || gone.Label != "/nowhere/gone" {
		t.Fatalf("gone group = %+v", gone)
	}
	if aiPart_(t, claude, "claude.debug").Level != aiSafe {
		t.Fatal("debug should be safe")
	}
	if p := aiPart_(t, claude, "claude.skills"); p.Level != aiProtected {
		t.Fatalf("skills = %+v", p)
	}
	// What the table does not know is listed but marked unknown.
	if p := aiPart_(t, claude, "unknown:newthing"); p.Level != aiUnknown || p.Size == 0 {
		t.Fatalf("unknown = %+v", p)
	}

	codex := aiTool_(t, res, "codex")
	months := aiPart_(t, codex, "codex.sessions")
	keys := []string{}
	for _, g := range months.Groups {
		keys = append(keys, g.Key)
	}
	if !slices.Equal(keys, []string{"2026/10", "2026/08"}) {
		t.Fatalf("months = %v", keys)
	}
	if months.Groups[0].Count != 2 || months.Groups[0].Recent != 1 {
		t.Fatalf("october = %+v", months.Groups[0])
	}
	// Only releases the current link does not point to are offered.
	rel := aiPart_(t, codex, "codex.oldReleases")
	if rel.Keep != "0.2.0-aarch64-apple-darwin" || len(rel.Groups) != 1 || rel.Groups[0].Key != "0.1.0-aarch64-apple-darwin" || rel.Groups[0].Label != "0.1.0" {
		t.Fatalf("releases = %+v", rel)
	}
	if logs := aiPart_(t, codex, "codex.logs"); logs.Files != 2 || logs.Level != aiSafe {
		t.Fatalf("logs = %+v", logs)
	}
	// plugins/cache is measured on its own; plugins reports the rest.
	cache := aiPart_(t, codex, "codex.pluginCache")
	plugins := aiPart_(t, codex, "codex.plugins")
	if cache.Files != 1 || plugins.Files != 1 {
		t.Fatalf("cache = %+v, plugins = %+v", cache, plugins)
	}
	for _, id := range []string{"codex.auth", "codex.config", "codex.state", "codex.threads"} {
		if p := aiPart_(t, codex, id); p.Level != aiProtected {
			t.Fatalf("%s = %+v", id, p)
		}
	}
	// The safe parts come first.
	if codex.Parts[0].Level != aiSafe {
		t.Fatalf("first part = %+v", codex.Parts[0])
	}
}

func TestListAITools(t *testing.T) {
	home := aiFixture(t)
	// Only Codex is installed now.
	if err := os.RemoveAll(filepath.Join(home, ".claude")); err != nil {
		t.Fatal(err)
	}
	list := (Cleaner{}).ListAITools()
	if len(list) != 7 || list[0].ID != "claude" || list[0].Installed || list[1].ID != "codex" || !list[1].Installed || list[1].Name != "Codex" || list[2].ID != "trae" || list[2].Installed || list[3].ID != "orca" || list[3].Name != "Orca" || list[3].Installed || list[4].ID != "zcode" || list[4].Name != "ZCode" || list[4].Installed || list[5].ID != "opencode" || list[5].Name != "OpenCode" || list[5].Installed || list[6].ID != "agy" || list[6].Name != "Antigravity CLI" || list[6].Installed {
		t.Fatalf("list = %+v", list)
	}
	// TRAE counts as installed with only its IDE.
	mustMkdir(t, filepath.Join(home, "Library/Application Support/Trae CN"))
	if list := (Cleaner{}).ListAITools(); !list[2].Installed {
		t.Fatalf("trae = %+v", list[2])
	}
	// Orca is installed when ~/.orca is a folder, not a file or a link.
	if err := os.WriteFile(filepath.Join(home, ".orca"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if list := (Cleaner{}).ListAITools(); list[3].Installed {
		t.Fatalf("orca as a file = %+v", list[3])
	}
	if err := os.Remove(filepath.Join(home, ".orca")); err != nil {
		t.Fatal(err)
	}
	mustMkdir(t, filepath.Join(home, "elsewhere"))
	if err := os.Symlink(filepath.Join(home, "elsewhere"), filepath.Join(home, ".orca")); err != nil {
		t.Fatal(err)
	}
	if list := (Cleaner{}).ListAITools(); list[3].Installed {
		t.Fatalf("orca as a link = %+v", list[3])
	}
	if err := os.Remove(filepath.Join(home, ".orca")); err != nil {
		t.Fatal(err)
	}
	mustMkdir(t, filepath.Join(home, ".orca"))
	if list := (Cleaner{}).ListAITools(); !list[3].Installed {
		t.Fatalf("orca = %+v", list[3])
	}
	// ZCode is installed when ~/.zcode or its desktop Application Support folder is a directory.
	if err := os.WriteFile(filepath.Join(home, ".zcode"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if list := (Cleaner{}).ListAITools(); list[4].Installed {
		t.Fatalf("zcode as a file = %+v", list[4])
	}
	if err := os.Remove(filepath.Join(home, ".zcode")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "elsewhere"), filepath.Join(home, ".zcode")); err != nil {
		t.Fatal(err)
	}
	if list := (Cleaner{}).ListAITools(); list[4].Installed {
		t.Fatalf("zcode as a link = %+v", list[4])
	}
	if err := os.Remove(filepath.Join(home, ".zcode")); err != nil {
		t.Fatal(err)
	}
	mustMkdir(t, filepath.Join(home, ".zcode"))
	if list := (Cleaner{}).ListAITools(); !list[4].Installed {
		t.Fatalf("zcode = %+v", list[4])
	}
	if err := os.RemoveAll(filepath.Join(home, ".zcode")); err != nil {
		t.Fatal(err)
	}
	mustMkdir(t, filepath.Join(home, "Library/Application Support/ZCode Preview"))
	if list := (Cleaner{}).ListAITools(); !list[4].Installed {
		t.Fatalf("zcode preview desktop = %+v", list[4])
	}
	if err := os.RemoveAll(filepath.Join(home, "Library/Application Support/ZCode Preview")); err != nil {
		t.Fatal(err)
	}
	mustMkdir(t, filepath.Join(home, "Library/Application Support/ZCode"))
	if list := (Cleaner{}).ListAITools(); !list[4].Installed {
		t.Fatalf("zcode desktop = %+v", list[4])
	}
	mustMkdir(t, filepath.Join(home, ".cache", "opencode"))
	if list := (Cleaner{}).ListAITools(); !list[5].Installed {
		t.Fatalf("opencode cache root = %+v", list[5])
	}
	mustMkdir(t, filepath.Join(home, ".gemini", "antigravity-cli"))
	if list := (Cleaner{}).ListAITools(); !list[6].Installed {
		t.Fatalf("agy home = %+v", list[6])
	}
}

func TestScanAIToolOne(t *testing.T) {
	aiFixture(t)
	res, err := (Cleaner{}).ScanAITool(context.Background(), "codex")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tools) != 1 || res.Tools[0].ID != "codex" || !res.Tools[0].Installed || res.ScannedAt == 0 {
		t.Fatalf("res = %+v", res)
	}
	aiPart_(t, res.Tools[0], "codex.sessions")
	if _, err := (Cleaner{}).ScanAITool(context.Background(), "nope"); err == nil || err.Error() != "unknown-tool" {
		t.Fatalf("unknown tool err = %v", err)
	}
}

func TestScanAIToolDetails(t *testing.T) {
	home := aiFixture(t)
	// More plugin cache folders than the page lists, sized so order is known.
	for i, size := range []int{9000, 1000, 5000, 3000, 7000, 2000, 6000, 4000, 8000, 500} {
		p := filepath.Join(home, ".codex/plugins/cache", "p"+string(rune('a'+i)), "f.bin")
		mustMkdir(t, filepath.Dir(p))
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, _ := (Cleaner{}).ScanAITool(context.Background(), "codex")
	codex := res.Tools[0]

	cache := aiPart_(t, codex, "codex.pluginCache")
	if len(cache.Top) != aiTopN || cache.More != 3 {
		t.Fatalf("top = %d, more = %d", len(cache.Top), cache.More)
	}
	for i := 1; i < len(cache.Top); i++ {
		if cache.Top[i].Size > cache.Top[i-1].Size {
			t.Fatalf("not sorted by size: %+v", cache.Top)
		}
	}
	if !cache.Top[0].IsDir || cache.Top[0].Path != filepath.Join(home, ".codex/plugins/cache/pa") {
		t.Fatalf("largest = %+v", cache.Top[0])
	}
	// Files a glob matched are listed by name.
	logs := aiPart_(t, codex, "codex.logs")
	names := []string{}
	for _, e := range logs.Top {
		names = append(names, e.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"logs_2.sqlite", "logs_2.sqlite-wal"}) || logs.Top[0].IsDir {
		t.Fatalf("logs top = %+v", logs.Top)
	}
	// plugins leaves its nested cache out of its own details.
	for _, e := range aiPart_(t, codex, "codex.plugins").Top {
		if e.Name == "cache" {
			t.Fatalf("plugins lists its nested cache: %+v", e)
		}
	}
	// Groups carry their folder; parts with groups have no top list.
	sessions := aiPart_(t, codex, "codex.sessions")
	if len(sessions.Top) != 0 || sessions.Groups[0].Path != filepath.Join(home, ".codex/sessions/2026/10") {
		t.Fatalf("sessions = %+v", sessions)
	}
	rel := aiPart_(t, codex, "codex.oldReleases")
	if rel.Groups[0].Path != filepath.Join(home, ".codex/packages/app-server-daemon/releases/0.1.0-aarch64-apple-darwin") {
		t.Fatalf("release path = %q", rel.Groups[0].Path)
	}
	claude, _ := (Cleaner{}).ScanAITool(context.Background(), "claude")
	for _, g := range aiPart_(t, claude.Tools[0], "claude.sessions").Groups {
		if g.Path != filepath.Join(home, ".claude/projects", g.Key) {
			t.Fatalf("project path = %q", g.Path)
		}
	}
}

func TestCleanAIToolsSafeParts(t *testing.T) {
	home := aiFixture(t)
	res, err := (Cleaner{}).CleanAITools(context.Background(), []AISelection{
		{Tool: "claude", Part: "claude.debug"},
		{Tool: "codex", Part: "codex.logs"},
		{Tool: "codex", Part: "codex.tmp"},
		{Tool: "codex", Part: "codex.pluginCache"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Freed == 0 {
		t.Fatalf("res = %+v", res)
	}
	for _, r := range res.Parts {
		if r.Skipped != "" || len(r.Failed) != 0 || r.Moved == 0 {
			t.Fatalf("part = %+v", r)
		}
	}
	for _, gone := range []string{".claude/debug", ".codex/logs_2.sqlite", ".codex/logs_2.sqlite-wal", ".codex/..codex-global-state.json.tmp-1-abc", ".codex/plugins/cache"} {
		if _, err := os.Lstat(filepath.Join(home, gone)); !os.IsNotExist(err) {
			t.Fatalf("%s should be in the Trash: %v", gone, err)
		}
	}
	// Everything went to the Trash, nothing was deleted.
	if !trashed(home, "debug") || !trashed(home, "logs_2.sqlite") || !trashed(home, "cache") {
		t.Fatal("expected items in the Trash")
	}
	// The plugins folder around the cache stays.
	if !fileExists(filepath.Join(home, ".codex/plugins/installed.json")) {
		t.Fatal("plugins/installed.json should stay")
	}
}

func TestCleanAIToolsRefusesProtectedAndUnknown(t *testing.T) {
	home := aiFixture(t)
	res, _ := (Cleaner{}).CleanAITools(context.Background(), []AISelection{
		{Tool: "codex", Part: "codex.auth"},
		{Tool: "codex", Part: "codex.config"},
		{Tool: "codex", Part: "codex.threads"},
		{Tool: "claude", Part: "claude.skills"},
		{Tool: "claude", Part: "unknown:newthing"},
		{Tool: "claude", Part: "nope"},
		{Tool: "other", Part: "claude.debug"},
	})
	want := []string{"blocked", "blocked", "blocked", "blocked", "unknown", "unknown", "unknown"}
	for i, r := range res.Parts {
		if r.Skipped != want[i] || r.Moved != 0 {
			t.Fatalf("part %d = %+v, want %s", i, r, want[i])
		}
	}
	for _, kept := range []string{".codex/auth.json", ".codex/config.toml", ".codex/thread_history_1.sqlite", ".claude/skills/mine/SKILL.md", ".claude/newthing/data.bin"} {
		if !fileExists(filepath.Join(home, kept)) {
			t.Fatalf("%s should stay", kept)
		}
	}
}

func TestCleanAIToolsSkipsRunningTool(t *testing.T) {
	home := aiFixture(t)
	aiProcesses = func() (string, error) {
		return "/bin/zsh\n/Users/me/.local/bin/claude --resume\n", nil
	}
	res, _ := (Cleaner{}).CleanAITools(context.Background(), []AISelection{
		{Tool: "claude", Part: "claude.debug"},
		{Tool: "codex", Part: "codex.logs"},
		{Tool: "claude", Part: "claude.sessions", Groups: []string{"-gone"}},
	})
	if res.Parts[0].Skipped != "running" || res.Parts[1].Skipped != "" {
		t.Fatalf("res = %+v", res.Parts)
	}
	if !fileExists(filepath.Join(home, ".claude/debug/a.txt")) {
		t.Fatal("a running tool's files should stay")
	}
	// Old sessions are not in use by a running tool and can still go.
	if r := res.Parts[2]; r.Skipped != "" || r.Moved != 1 {
		t.Fatalf("sessions while running = %+v", r)
	}
	scan, _ := (Cleaner{}).ScanAITools(context.Background())
	if !aiTool_(t, scan, "claude").Running || aiTool_(t, scan, "codex").Running {
		t.Fatal("scan should report Claude Code running")
	}
}

func TestCleanAIToolsFailsClosedWithoutProcesses(t *testing.T) {
	home := aiFixture(t)
	aiProcesses = func() (string, error) { return "", errors.New("ps failed") }
	res, _ := (Cleaner{}).CleanAITools(context.Background(), []AISelection{{Tool: "codex", Part: "codex.logs"}})
	if res.Parts[0].Skipped != "running" {
		t.Fatalf("res = %+v", res.Parts)
	}
	if !fileExists(filepath.Join(home, ".codex/logs_2.sqlite")) {
		t.Fatal("nothing should move when processes cannot be listed")
	}
}

func TestCleanAIToolsSessionsKeepRecent(t *testing.T) {
	home := aiFixture(t)
	res, _ := (Cleaner{}).CleanAITools(context.Background(), []AISelection{
		{Tool: "claude", Part: "claude.sessions", Groups: []string{"-work-app"}},
		{Tool: "codex", Part: "codex.sessions", Groups: []string{"2026/10"}},
	})
	claude, codex := res.Parts[0], res.Parts[1]
	if claude.Skipped != "" || claude.Kept != 1 || claude.Moved != 2 {
		t.Fatalf("claude = %+v", claude)
	}
	// The old transcript and its subagent folder went; today's stays.
	if fileExists(filepath.Join(home, ".claude/projects/-work-app/old.jsonl")) || fileExists(filepath.Join(home, ".claude/projects/-work-app/old")) {
		t.Fatal("old session should be in the Trash")
	}
	if !fileExists(filepath.Join(home, ".claude/projects/-work-app/new.jsonl")) {
		t.Fatal("recent session should stay")
	}
	if !fileExists(filepath.Join(home, ".claude/projects/-gone/s.jsonl")) {
		t.Fatal("unselected project should stay")
	}
	if codex.Kept != 1 || codex.Moved != 1 {
		t.Fatalf("codex = %+v", codex)
	}
	if fileExists(filepath.Join(home, ".codex/sessions/2026/10/01/rollout-c.jsonl")) {
		t.Fatal("old rollout should be in the Trash")
	}
	if !fileExists(filepath.Join(home, ".codex/sessions/2026/10/16/rollout-b.jsonl")) || !fileExists(filepath.Join(home, ".codex/sessions/2026/08/03/rollout-a.jsonl")) {
		t.Fatal("recent and unselected rollouts should stay")
	}
}

func TestCleanAIToolsSessionsNeedGroups(t *testing.T) {
	home := aiFixture(t)
	res, _ := (Cleaner{}).CleanAITools(context.Background(), []AISelection{
		{Tool: "claude", Part: "claude.sessions"},
		{Tool: "codex", Part: "codex.sessions", Groups: []string{"../../auth.json"}},
		{Tool: "codex", Part: "codex.sessions", Groups: []string{"2026"}},
		{Tool: "claude", Part: "claude.sessions", Groups: []string{"-work-app/../../../.ssh"}},
		{Tool: "codex", Part: "codex.oldReleases", Groups: []string{"0.2.0-aarch64-apple-darwin"}},
		{Tool: "codex", Part: "codex.oldReleases"},
	})
	for i, r := range res.Parts {
		if r.Skipped != "blocked" || r.Moved != 0 {
			t.Fatalf("part %d = %+v", i, r)
		}
	}
	if !fileExists(filepath.Join(home, ".codex/auth.json")) || !fileExists(filepath.Join(home, ".codex/packages/app-server-daemon/releases/0.2.0-aarch64-apple-darwin/bin/codex")) {
		t.Fatal("refused selections should move nothing")
	}
}

func TestCleanAIToolsOldReleases(t *testing.T) {
	home := aiFixture(t)
	res, _ := (Cleaner{}).CleanAITools(context.Background(), []AISelection{
		{Tool: "codex", Part: "codex.oldReleases", Groups: []string{"0.1.0-aarch64-apple-darwin"}},
	})
	if r := res.Parts[0]; r.Skipped != "" || r.Moved != 1 || r.Freed == 0 {
		t.Fatalf("res = %+v", r)
	}
	rel := filepath.Join(home, ".codex/packages/app-server-daemon/releases")
	if fileExists(filepath.Join(rel, "0.1.0-aarch64-apple-darwin")) || !fileExists(filepath.Join(rel, "0.2.0-aarch64-apple-darwin/bin/codex")) {
		t.Fatal("only the old release should move")
	}
}

func TestCleanAIToolsNoCurrentLinkOffersNoRelease(t *testing.T) {
	home := aiFixture(t)
	if err := os.Remove(filepath.Join(home, ".codex/packages/app-server-daemon/current")); err != nil {
		t.Fatal(err)
	}
	scan, _ := (Cleaner{}).ScanAITools(context.Background())
	for _, p := range aiTool_(t, scan, "codex").Parts {
		if p.ID == "codex.oldReleases" {
			t.Fatalf("releases offered without a current link: %+v", p)
		}
	}
	res, _ := (Cleaner{}).CleanAITools(context.Background(), []AISelection{
		{Tool: "codex", Part: "codex.oldReleases", Groups: []string{"0.1.0-aarch64-apple-darwin"}},
	})
	if res.Parts[0].Skipped != "blocked" {
		t.Fatalf("res = %+v", res.Parts[0])
	}
}

func TestAIRemovableRefusesLinksOut(t *testing.T) {
	home := aiFixture(t)
	outside := filepath.Join(home, "Documents", "precious")
	mustMkdir(t, outside)
	debug := filepath.Join(home, ".claude", "debug")
	if err := os.RemoveAll(debug); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, debug); err != nil {
		t.Fatal(err)
	}
	res, _ := (Cleaner{}).CleanAITools(context.Background(), []AISelection{{Tool: "claude", Part: "claude.debug"}})
	if res.Parts[0].Moved != 0 {
		t.Fatalf("res = %+v", res.Parts[0])
	}
	if !fileExists(outside) {
		t.Fatal("a linked folder outside the tool must stay")
	}
}

func TestAIRunningMatches(t *testing.T) {
	saved := aiProcesses
	t.Cleanup(func() { aiProcesses = saved })
	cases := map[string][]string{
		"/Users/me/.local/bin/claude\n":                                                                              {"claude"},
		"node /usr/local/bin/claude-code-acp\n":                                                                      {"claude"},
		"/Users/me/.codex/packages/app-server-daemon/current/bin/codex app-server\n":                                 {"codex"},
		"/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex -c x app-server\n": {"codex"},
		"/opt/homebrew/bin/codex exec hi\n":                                                                          {"codex"},
		"/Applications/Obsidian.app/Contents/MacOS/Obsidian\n":                                                       {},
		"vim notes-about-claude.txt\n":                                                                               {},
		"/Users/me/.local/share/traex/current/traex\n":                                                               {"trae"},
		"/Applications/Trae CN.app/Contents/Frameworks/Trae CN Helper.app/Contents/MacOS/Trae CN Helper\n":           {"trae:ide"},
		"/Applications/Trae.app/Contents/MacOS/Electron\n":                                                           {"trae:ide"},
		"vim trae-notes.md\n":                                                                                        {},
		"node /Users/me/.nvm/versions/node/v22.23.1/bin/orca\n":                                                      {"orca"},
		"node /Users/me/.nvm/versions/node/v22.23.1/bin/orca --resume\n":                                             {"orca"},
		"node /Users/me/.nvm/versions/node/v22.23.1/lib/node_modules/@blade-ai/orca/bin/orca.js\n":                   {"orca"},
		"/Users/me/.nvm/versions/node/v22.23.1/lib/node_modules/@blade-ai/orca/node_modules/@blade-ai/orca-darwin-arm64/vendor/aarch64-apple-darwin/bin/orca --resume\n": {"orca"},
		"/opt/homebrew/lib/node_modules/@blade-ai/orca-darwin-arm64/vendor/aarch64-apple-darwin/bin/orca\n":                                                              {"orca"},
		"orca --continue\n": {"orca"},
		"node /Users/me/work/node_modules/@blade-ai/orca-sdk/dist/index.js\n": {},
		"/Applications/OrcaSlicer.app/Contents/MacOS/OrcaSlicer\n":            {},
		"vim orca-notes.md\n": {},
	}
	for ps, want := range cases {
		aiProcesses = func() (string, error) { return ps, nil }
		got := []string{}
		for id, on := range aiRunning() {
			if on {
				got = append(got, id)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%q: running = %v, want %v", ps, got, want)
		}
	}
}

// traeFixture lays out TRAE's CLI and IDE folders in a test home.
func traeFixture(t *testing.T) (home string, project string) {
	t.Helper()
	home = aiFixture(t)
	now := aiNow()
	old, recent := now.Add(-40*24*time.Hour), now.Add(-2*time.Hour)
	write := func(rel, body string, size int, mod time.Time) {
		t.Helper()
		p := filepath.Join(home, rel)
		mustMkdir(t, filepath.Dir(p))
		data := []byte(body)
		if len(data) < size {
			data = append(data, make([]byte, size-len(data))...)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	project = filepath.Join(home, "work", "app")
	meta := func(cwd string) string { return `{"type":"session_meta","payload":{"cwd":"` + cwd + `"}}` + "\n" }
	// CLI
	day := ".trae/cli/sessions/2026/09/06/"
	write(day+"rollout-a.jsonl", meta(project), 8192, old)
	write(day+"rollout-a.artifacts/tool-results/r.txt", "", 4096, old)
	write(".trae/cli/sessions/2026/10/16/rollout-b.jsonl", meta(project), 8192, recent)
	write(".trae/cli/sessions/2026/09/07/rollout-c.jsonl", meta("/nowhere/gone"), 8192, old)
	write(".trae/cli/log/tui.log", "", 4096, old)
	write(".trae/cli/auth.json", "{}", 100, old)
	write(".trae/traecli.toml", "", 100, old)
	// IDE
	ide := "Library/Application Support/Trae CN/"
	write(ide+"ModularData/ai-agent/database.db", "", 16384, old)
	write(ide+"ModularData/ai-agent/database.db-wal", "", 4096, recent)
	write(ide+"ModularData/ai-agent/snapshot/s1/f", "", 4096, old)
	write(ide+"logs/20261001T100000/main.log", "", 8192, old)
	write(ide+"logs/20261016T100000/main.log", "", 4096, recent)
	write(ide+"CachedData/abc/chrome/js/x.code", "", 8192, old)
	write(ide+"Partitions/trae-webview/Cache/Cache_Data/data_0", "", 8192, old)
	write(ide+"Partitions/trae-webview/Cookies", "", 4096, old)
	write(ide+"User/settings.json", "{}", 100, old)
	write(ide+"Cookies", "", 4096, old)
	write(".trae-cn/extensions/e/package.json", "{}", 100, old)
	write(".trae-cn/trae-browser-screenshots/a.png", "", 4096, old)
	write("Library/Caches/Trae CN/update.zip", "", 8192, old)
	return home, project
}

func TestScanAIToolTRAE(t *testing.T) {
	home, project := traeFixture(t)
	res, err := (Cleaner{}).ScanAITool(context.Background(), "trae")
	if err != nil {
		t.Fatal(err)
	}
	trae := res.Tools[0]
	if !trae.Installed || trae.Running || trae.Size == 0 {
		t.Fatalf("trae = %+v", trae)
	}
	// CLI sessions are grouped by project; artifacts count with their session.
	sessions := aiPart_(t, trae, "trae.sessions")
	var app, gone AIGroup
	for _, g := range sessions.Groups {
		switch g.Key {
		case project:
			app = g
		case "/nowhere/gone":
			gone = g
		}
	}
	if app.Count != 2 || app.Recent != 1 || app.Gone || app.Size < 8192*2+4096 {
		t.Fatalf("app group = %+v", app)
	}
	if !gone.Gone || gone.Count != 1 {
		t.Fatalf("gone group = %+v", gone)
	}
	// IDE parts come from its own folders.
	ide := filepath.Join(home, "Library/Application Support/Trae CN")
	chats := aiPart_(t, trae, "trae.ide.chats")
	if chats.Level != aiSensitive || chats.Files != 2 || chats.Path != filepath.Join(ide, "ModularData/ai-agent/database.db*") {
		t.Fatalf("chats = %+v", chats)
	}
	if p := aiPart_(t, trae, "trae.ide.logs"); p.Level != aiSafe || p.Path != filepath.Join(ide, "logs") {
		t.Fatalf("logs = %+v", p)
	}
	if p := aiPart_(t, trae, "trae.ide.update"); p.Level != aiSafe || p.Path != filepath.Join(home, "Library/Caches/Trae CN/update.zip") {
		t.Fatalf("update = %+v", p)
	}
	// The webview cache is measured on its own; the partition reports the rest.
	if cache, data := aiPart_(t, trae, "trae.ide.webCache"), aiPart_(t, trae, "trae.ide.webData"); cache.Files != 1 || data.Files != 1 || data.Level != aiProtected {
		t.Fatalf("webCache = %+v, webData = %+v", cache, data)
	}
	for _, id := range []string{"trae.auth", "trae.config", "trae.ide.user", "trae.ide.extensions"} {
		if p := aiPart_(t, trae, id); p.Level != aiProtected {
			t.Fatalf("%s = %+v", id, p)
		}
	}
	// What the IDE folder holds besides the known parts is one unknown item.
	if p := aiPart_(t, trae, "unknown:ide"); p.Level != aiUnknown || p.Files != 1 {
		t.Fatalf("unknown ide = %+v", p)
	}
}

// TestAIPartsAddUp: every file under a tool's folders counts in one part, so
// the parts add up to the folders. The release in use counts in the protected
// packages part; what a folder holds next to known parts (TRAE's CLI binary
// beside its sessions, the IDE's other agent data) is listed as unknown.
func TestAIPartsAddUp(t *testing.T) {
	home, _ := traeFixture(t)
	for rel, size := range map[string]int{
		".trae/cli/bin/traecli":  16384,
		".trae/cli/version.json": 100,
		"Library/Application Support/Trae CN/ModularData/other/state.db": 4096,
	} {
		p := filepath.Join(home, rel)
		mustMkdir(t, filepath.Dir(p))
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	res, err := (Cleaner{}).ScanAITools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range aiTools {
		var want, got int64
		for _, key := range aiRootKeys(tool) {
			if root := aiRootDir(tool, key); root != "" {
				size, _, _ := measureAI(ctx, root, nil)
				want += size
			}
		}
		for _, p := range aiTool_(t, res, tool.ID).Parts {
			got += p.Size
		}
		if got != want {
			t.Errorf("%s: parts add up to %d, folders hold %d", tool.ID, got, want)
		}
	}
	codex := aiTool_(t, res, "codex")
	current, _, _ := measureAI(ctx, filepath.Join(home, ".codex/packages/app-server-daemon/releases/0.2.0-aarch64-apple-darwin"), nil)
	if p := aiPart_(t, codex, "codex.packages"); p.Level != aiProtected || p.Files != 1 || p.Size != current {
		t.Errorf("packages = %+v, want the release in use (%d bytes)", p, current)
	}
	trae := aiTool_(t, res, "trae")
	if p := aiPart_(t, trae, "unknown:cli"); p.Level != aiUnknown || p.Name != "cli" || p.Path != filepath.Join(home, ".trae/cli") || p.Files != 2 {
		t.Errorf("unknown cli = %+v", p)
	}
	if p := aiPart_(t, trae, "unknown:ide"); p.Files != 2 {
		t.Errorf("unknown ide = %+v", p)
	}
}

func TestCleanAIToolsTRAE(t *testing.T) {
	home, project := traeFixture(t)
	ide := filepath.Join(home, "Library/Application Support/Trae CN")
	res, _ := (Cleaner{}).CleanAITools(context.Background(), []AISelection{
		{Tool: "trae", Part: "trae.sessions", Groups: []string{project}},
		{Tool: "trae", Part: "trae.ide.logs"},
		{Tool: "trae", Part: "trae.ide.update"},
	})
	sessions, logs, update := res.Parts[0], res.Parts[1], res.Parts[2]
	// The old session goes with its artifacts; today's stays.
	if sessions.Skipped != "" || sessions.Kept != 1 || sessions.Moved != 2 {
		t.Fatalf("sessions = %+v", sessions)
	}
	if fileExists(filepath.Join(home, ".trae/cli/sessions/2026/09/06/rollout-a.jsonl")) || fileExists(filepath.Join(home, ".trae/cli/sessions/2026/09/06/rollout-a.artifacts")) {
		t.Fatal("old session should be in the Trash")
	}
	if !fileExists(filepath.Join(home, ".trae/cli/sessions/2026/10/16/rollout-b.jsonl")) || !fileExists(filepath.Join(home, ".trae/cli/sessions/2026/09/07/rollout-c.jsonl")) {
		t.Fatal("recent and unselected sessions should stay")
	}
	// IDE logs go run by run; the folder stays.
	if logs.Skipped != "" || logs.Moved != 2 || !fileExists(filepath.Join(ide, "logs")) || fileExists(filepath.Join(ide, "logs/20261001T100000")) {
		t.Fatalf("logs = %+v", logs)
	}
	if update.Moved != 1 || fileExists(filepath.Join(home, "Library/Caches/Trae CN/update.zip")) {
		t.Fatalf("update = %+v", update)
	}
	// A cwd outside the sessions folder is not a path to clean.
	bad, _ := (Cleaner{}).CleanAITools(context.Background(), []AISelection{{Tool: "trae", Part: "trae.sessions", Groups: []string{"relative/dir"}}})
	if bad.Parts[0].Skipped != "blocked" || !fileExists(project) {
		t.Fatalf("bad = %+v", bad.Parts[0])
	}
}

func TestAITargetsTRAEIDEChatsRetention(t *testing.T) {
	// Removing the family-wide age/safety check must expose the old DB
	// alongside a recent or unsafe sidecar, rather than keep every member.
	for _, tc := range []struct {
		name, member string
		age          time.Duration
		unsafe       string
		wantKept     int64
	}{
		{name: "old family"},
		{name: "recent DB", member: "database.db", age: 2 * time.Hour, wantKept: 3},
		{name: "old DB recent WAL", member: "database.db-wal", age: 2 * time.Hour, wantKept: 3},
		{name: "old DB recent SHM", member: "database.db-shm", age: 2 * time.Hour, wantKept: 3},
		{name: "WAL exactly at cutoff", member: "database.db-wal", age: 24 * time.Hour, wantKept: 3},
		{name: "SHM just before cutoff", member: "database.db-shm", age: 24*time.Hour + time.Nanosecond},
		{name: "future DB", member: "database.db", age: -time.Hour, wantKept: 3},
		{name: "dangling WAL", member: "database.db-wal", unsafe: "link", wantKept: 3},
		{name: "SHM directory", member: "database.db-shm", unsafe: "directory", wantKept: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, _ := traeFixture(t)
			root := filepath.Join(home, "Library/Application Support/Trae CN")
			dir := filepath.Join(root, "ModularData/ai-agent")
			family := []string{
				filepath.Join(dir, "database.db"),
				filepath.Join(dir, "database.db-shm"),
				filepath.Join(dir, "database.db-wal"),
			}
			if err := os.WriteFile(family[1], []byte("shared memory"), 0o644); err != nil {
				t.Fatal(err)
			}
			old := aiNow().Add(-40 * 24 * time.Hour)
			for _, path := range family {
				mod := old
				if filepath.Base(path) == tc.member {
					mod = aiNow().Add(-tc.age)
				}
				if err := os.Chtimes(path, mod, mod); err != nil {
					t.Fatal(err)
				}
			}
			if tc.unsafe != "" {
				path := filepath.Join(dir, tc.member)
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if tc.unsafe == "link" {
					if err := os.Symlink(filepath.Join(home, "missing"), path); err != nil {
						t.Fatal(err)
					}
				} else {
					mustMkdir(t, path)
					if err := os.Chtimes(path, old, old); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Chtimes(dir, old, old); err != nil {
					t.Fatal(err)
				}
			}
			tool, part, ok := findAIPart("trae", "trae.ide.chats")
			if !ok {
				t.Fatal("missing TRAE IDE chats part")
			}
			targets, kept, err := aiTargets(root, tool, part, nil)
			if err != nil || kept != tc.wantKept {
				t.Fatalf("targets=%v kept=%d err=%v; want kept=%d", targets, kept, err, tc.wantKept)
			}
			if tc.wantKept > 0 {
				if len(targets) != 0 {
					t.Fatalf("retained family has cleanup targets: %v", targets)
				}
			} else if !slices.Equal(targets, family) {
				t.Fatalf("old family targets=%v, want %v", targets, family)
			}
		})
	}
}

func TestCleanAIToolsTRAEIDEChatsRetention(t *testing.T) {
	for _, recent := range []bool{true, false} {
		name := "old family moves to temporary Trash"
		if recent {
			name = "recent WAL keeps old DB and SHM"
		}
		t.Run(name, func(t *testing.T) {
			home, _ := traeFixture(t)
			dir := filepath.Join(home, "Library/Application Support/Trae CN/ModularData/ai-agent")
			family := []string{"database.db", "database.db-wal", "database.db-shm"}
			if err := os.WriteFile(filepath.Join(dir, family[2]), []byte("shared memory"), 0o644); err != nil {
				t.Fatal(err)
			}
			old := aiNow().Add(-40 * 24 * time.Hour)
			for _, member := range family {
				if recent && member == "database.db-wal" {
					continue
				}
				if err := os.Chtimes(filepath.Join(dir, member), old, old); err != nil {
					t.Fatal(err)
				}
			}
			scan, err := (Cleaner{}).ScanAITool(context.Background(), "trae")
			if err != nil {
				t.Fatal(err)
			}
			chats := aiPart_(t, scan.Tools[0], "trae.ide.chats")
			if chats.Level != aiSensitive || chats.Files != 3 || len(chats.Groups) != 0 {
				t.Fatalf("database files must not claim a conversation count: %+v", chats)
			}
			res, err := (Cleaner{}).CleanAITools(context.Background(), []AISelection{{Tool: "trae", Part: "trae.ide.chats"}})
			if err != nil {
				t.Fatal(err)
			}
			r := res.Parts[0]
			if recent {
				if r.Kept != 3 || r.Moved != 0 || r.Freed != 0 || res.Freed != 0 || r.Skipped != "in-use" || len(r.Failed) != 0 {
					t.Fatalf("recent family = %+v", res)
				}
			} else if r.Kept != 0 || r.Moved != 3 || r.Freed != chats.Size || res.Freed != chats.Size || r.Skipped != "" || len(r.Failed) != 0 {
				t.Fatalf("old family = %+v; scanned bytes=%d", res, chats.Size)
			}
			for _, member := range family {
				if fileExists(filepath.Join(dir, member)) != recent || trashed(home, member) == recent {
					t.Fatalf("%s source/temporary Trash does not match retention=%v", member, recent)
				}
			}
			for _, protected := range []string{".trae/cli/auth.json", ".trae/traecli.toml", "Library/Application Support/Trae CN/User/settings.json", ".trae-cn/extensions/e/package.json"} {
				if !fileExists(filepath.Join(home, protected)) {
					t.Fatalf("protected file moved: %s", protected)
				}
			}
		})
	}
}

func TestCleanAIToolsTRAEIDEChatsSafety(t *testing.T) {
	for _, tc := range []struct {
		name, part, skipped string
		running, failed     bool
	}{
		{name: "running IDE", part: "trae.ide.chats", running: true, skipped: "running"},
		{name: "failed usage probe", part: "trae.ide.chats", failed: true, skipped: "in-use"},
		{name: "protected User", part: "trae.ide.user", skipped: "blocked"},
		{name: "unknown IDE data", part: "unknown:ide", skipped: "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, _ := traeFixture(t)
			dir := filepath.Join(home, "Library/Application Support/Trae CN/ModularData/ai-agent")
			old := aiNow().Add(-40 * 24 * time.Hour)
			for _, member := range []string{"database.db", "database.db-wal"} {
				if err := os.Chtimes(filepath.Join(dir, member), old, old); err != nil {
					t.Fatal(err)
				}
			}
			r := cleanAIPart(AISelection{Tool: "trae", Part: tc.part}, map[string]bool{"trae:ide": tc.running}, &usageGuard{failed: tc.failed})
			if r.Skipped != tc.skipped || r.Moved != 0 || r.Freed != 0 || len(r.Failed) != 0 {
				t.Fatalf("safety result = %+v, want skipped=%s", r, tc.skipped)
			}
			if tc.failed && r.Kept != 2 {
				t.Fatalf("failed usage probe kept=%d, want 2 file items", r.Kept)
			}
			for _, member := range []string{"database.db", "database.db-wal"} {
				if !fileExists(filepath.Join(dir, member)) || trashed(home, member) {
					t.Fatalf("%s moved despite safety guard", member)
				}
			}
		})
	}
}

func TestCleanAIToolsTRAEApps(t *testing.T) {
	home, _ := traeFixture(t)
	ide := filepath.Join(home, "Library/Application Support/Trae CN")
	// The IDE runs, the CLI does not.
	aiProcesses = func() (string, error) {
		return "/Applications/Trae CN.app/Contents/MacOS/Electron\n", nil
	}
	res, _ := (Cleaner{}).ScanAITool(context.Background(), "trae")
	trae := res.Tools[0]
	if !trae.Running || !slices.Equal(trae.RunningApps, []string{"ide"}) {
		t.Fatalf("trae = %+v", trae)
	}
	if !aiPart_(t, trae, "trae.ide.cachedData").Running || aiPart_(t, trae, "trae.logs").Running {
		t.Fatal("only the IDE's parts should be marked running")
	}
	clean, _ := (Cleaner{}).CleanAITools(context.Background(), []AISelection{
		{Tool: "trae", Part: "trae.ide.cachedData"},
		{Tool: "trae", Part: "trae.logs"},
	})
	if clean.Parts[0].Skipped != "running" || !fileExists(filepath.Join(ide, "CachedData")) {
		t.Fatalf("cachedData = %+v", clean.Parts[0])
	}
	if clean.Parts[1].Skipped != "" || clean.Parts[1].Moved != 1 {
		t.Fatalf("cli logs = %+v", clean.Parts[1])
	}
}

// orcaFixture lays out Orca's folder in a test home: sessions in two months
// (one written two hours ago), task sessions, logs, caches, sign-in,
// settings and memory, and entries the table does not know.
func orcaFixture(t *testing.T) string {
	t.Helper()
	home := aiFixture(t)
	now := aiNow()
	old, recent := now.Add(-40*24*time.Hour), now.Add(-2*time.Hour)
	write := func(rel string, size int, mod time.Time) {
		t.Helper()
		p := filepath.Join(home, ".orca", rel)
		mustMkdir(t, filepath.Dir(p))
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	write("sessions/2026/09/03/session-1757000000000-a.jsonl", 8192, old)
	write("sessions/2026/10/01/session-1759300000000-b.jsonl", 8192, old)
	write("sessions/2026/10/16/session-1760600000000-c.jsonl", 4096, recent)
	write("task-sessions/0b7c/state.json", 4096, old)
	write("task-sessions/9f21/state.json", 8192, old)
	write("logs/orca.log", 4096, old)
	write("summary_cache/a.json", 4096, old)
	write("pricing-cache.json", 4096, old)
	write("auth.json", 100, old)
	write("config.toml", 100, old)
	write("folder_trust.toml", 100, old)
	write("onboarding.toml", 100, old)
	write("memory/notes.md", 4096, old)
	write("history.jsonl", 4096, old)
	write("goals.sqlite3", 4096, old)
	write("sessions-index.sqlite3", 4096, old)
	write("rewind/r1/snapshot", 4096, old)
	write("operations/op.json", 4096, old)
	write("agent-events.jsonl", 4096, old)
	write("orca.lock", 10, old)
	return home
}

func TestScanAIToolOrca(t *testing.T) {
	home := orcaFixture(t)
	ctx := context.Background()
	res, err := (Cleaner{}).ScanAITool(ctx, "orca")
	if err != nil {
		t.Fatal(err)
	}
	orca := res.Tools[0]
	root := filepath.Join(home, ".orca")
	if !orca.Installed || orca.Running || orca.Name != "Orca" || orca.Path != root || orca.Size == 0 {
		t.Fatalf("orca = %+v", orca)
	}
	// Each part has its level and accounts for exactly its own files.
	for _, want := range []struct {
		id, level, path string
	}{
		{"orca.sessions", aiSensitive, "sessions"},
		{"orca.taskSessions", aiOptional, "task-sessions"},
		{"orca.logs", aiSafe, "logs"},
		{"orca.summaryCache", aiSafe, "summary_cache"},
		{"orca.pricingCache", aiSafe, "pricing-cache.json"},
		{"orca.auth", aiProtected, "auth.json"},
		{"orca.config", aiProtected, "config.toml"},
		{"orca.folderTrust", aiProtected, "folder_trust.toml"},
		{"orca.onboarding", aiProtected, "onboarding.toml"},
		{"orca.memory", aiProtected, "memory"},
		{"orca.history", aiProtected, "history.jsonl"},
		{"orca.goals", aiProtected, "goals.sqlite3"},
		{"orca.sessionsIndex", aiProtected, "sessions-index.sqlite3"},
		{"unknown:rewind", aiUnknown, "rewind"},
		{"unknown:operations", aiUnknown, "operations"},
		{"unknown:agent-events.jsonl", aiUnknown, "agent-events.jsonl"},
		{"unknown:orca.lock", aiUnknown, "orca.lock"},
	} {
		p := aiPart_(t, orca, want.id)
		size, files, _ := measureAI(ctx, filepath.Join(root, want.path), nil)
		if p.Level != want.level || p.Path != filepath.Join(root, want.path) || p.Size != size || p.Files != files || size == 0 {
			t.Errorf("%s = %+v, want level %s, %d bytes in %d files", want.id, p, want.level, size, files)
		}
	}
	if len(orca.Parts) != 17 {
		t.Errorf("orca has %d parts: %+v", len(orca.Parts), orca.Parts)
	}
	// Sessions are offered by month; the one written today counts as recent.
	sessions := aiPart_(t, orca, "orca.sessions")
	keys := []string{}
	for _, g := range sessions.Groups {
		keys = append(keys, g.Key)
	}
	if !slices.Equal(keys, []string{"2026/10", "2026/09"}) || !sessions.RunSafe {
		t.Fatalf("sessions = %+v", sessions)
	}
	if oct, sep := sessions.Groups[0], sessions.Groups[1]; oct.Count != 2 || oct.Recent != 1 || oct.Path != filepath.Join(root, "sessions/2026/10") || sep.Count != 1 || sep.Recent != 0 {
		t.Fatalf("months = %+v", sessions.Groups)
	}
	// Task sessions go whole, and the page lists them one by one.
	tasks := aiPart_(t, orca, "orca.taskSessions")
	if len(tasks.Groups) != 0 || len(tasks.Top) != 2 || tasks.Top[0].Name != "9f21" || !tasks.Top[0].IsDir || tasks.RunSafe {
		t.Fatalf("task sessions = %+v", tasks)
	}
	// The safe parts come first, and the parts add up to the folder.
	if orca.Parts[0].Level != aiSafe {
		t.Fatalf("first part = %+v", orca.Parts[0])
	}
	var got int64
	for _, p := range orca.Parts {
		got += p.Size
	}
	if want, _, _ := measureAI(ctx, root, nil); got != want {
		t.Fatalf("parts add up to %d, the folder holds %d", got, want)
	}
}

func TestCleanAIToolsOrca(t *testing.T) {
	home := orcaFixture(t)
	ctx := context.Background()
	root := filepath.Join(home, ".orca")
	scan, _ := (Cleaner{}).ScanAITool(ctx, "orca")
	res, err := (Cleaner{}).CleanAITools(ctx, []AISelection{
		{Tool: "orca", Part: "orca.sessions", Groups: []string{"2026/10"}},
		{Tool: "orca", Part: "orca.taskSessions"},
		{Tool: "orca", Part: "orca.logs"},
		{Tool: "orca", Part: "orca.summaryCache"},
		{Tool: "orca", Part: "orca.pricingCache"},
	})
	if err != nil {
		t.Fatal(err)
	}
	sessions, tasks := res.Parts[0], res.Parts[1]
	// October's old session goes; today's stays, and September was not picked.
	if sessions.Skipped != "" || sessions.Moved != 1 || sessions.Kept != 1 || len(sessions.Failed) != 0 {
		t.Fatalf("sessions = %+v", sessions)
	}
	if fileExists(filepath.Join(root, "sessions/2026/10/01/session-1759300000000-b.jsonl")) || !trashed(home, "session-1759300000000-b.jsonl") {
		t.Fatal("the old October session should be in the Trash")
	}
	if !fileExists(filepath.Join(root, "sessions/2026/10/16/session-1760600000000-c.jsonl")) || !fileExists(filepath.Join(root, "sessions/2026/09/03/session-1757000000000-a.jsonl")) {
		t.Fatal("the recent and the unpicked sessions should stay")
	}
	// Task sessions go one by one; their folder stays.
	if tasks.Skipped != "" || tasks.Moved != 2 || tasks.Freed != aiPart_(t, scan.Tools[0], "orca.taskSessions").Size {
		t.Fatalf("task sessions = %+v", tasks)
	}
	if !fileExists(filepath.Join(root, "task-sessions")) || fileExists(filepath.Join(root, "task-sessions/0b7c")) || !trashed(home, "0b7c") || !trashed(home, "9f21") {
		t.Fatal("each task session should be in the Trash, the folder kept")
	}
	for i, id := range []string{"orca.logs", "orca.summaryCache", "orca.pricingCache"} {
		r := res.Parts[2+i]
		p := aiPart_(t, scan.Tools[0], id)
		if r.Skipped != "" || r.Moved != 1 || r.Freed != p.Size || fileExists(p.Path) || !trashed(home, filepath.Base(p.Path)) {
			t.Fatalf("%s = %+v", id, r)
		}
	}
	// Sign-in, settings, memory and what the table does not know are refused.
	refused, _ := (Cleaner{}).CleanAITools(ctx, []AISelection{
		{Tool: "orca", Part: "orca.auth"},
		{Tool: "orca", Part: "orca.config"},
		{Tool: "orca", Part: "orca.memory"},
		{Tool: "orca", Part: "orca.history"},
		{Tool: "orca", Part: "orca.sessionsIndex"},
		{Tool: "orca", Part: "unknown:rewind"},
		{Tool: "orca", Part: "orca.sessions"},
		{Tool: "orca", Part: "orca.sessions", Groups: []string{"../../auth.json"}},
	})
	want := []string{"blocked", "blocked", "blocked", "blocked", "blocked", "unknown", "blocked", "blocked"}
	for i, r := range refused.Parts {
		if r.Skipped != want[i] || r.Moved != 0 {
			t.Fatalf("part %d = %+v, want %s", i, r, want[i])
		}
	}
	for _, kept := range []string{"auth.json", "config.toml", "folder_trust.toml", "onboarding.toml", "memory/notes.md", "history.jsonl", "goals.sqlite3", "sessions-index.sqlite3", "rewind/r1/snapshot", "operations/op.json", "agent-events.jsonl", "orca.lock"} {
		if !fileExists(filepath.Join(root, kept)) {
			t.Fatalf("%s should stay", kept)
		}
	}
}

func TestCleanAIToolsOrcaRunning(t *testing.T) {
	home := orcaFixture(t)
	root := filepath.Join(home, ".orca")
	aiProcesses = func() (string, error) {
		return "/bin/zsh\nnode /Users/me/.nvm/versions/node/v22.23.1/bin/orca --resume\n", nil
	}
	scan, _ := (Cleaner{}).ScanAITools(context.Background())
	orca := aiTool_(t, scan, "orca")
	if !orca.Running || !slices.Equal(orca.RunningApps, []string{"cli"}) || aiTool_(t, scan, "claude").Running || aiTool_(t, scan, "codex").Running {
		t.Fatalf("orca = %+v", orca)
	}
	if p := aiPart_(t, orca, "orca.logs"); !p.Running || p.RunSafe {
		t.Fatalf("logs = %+v", p)
	}
	res, _ := (Cleaner{}).CleanAITools(context.Background(), []AISelection{
		{Tool: "orca", Part: "orca.logs"},
		{Tool: "orca", Part: "orca.summaryCache"},
		{Tool: "orca", Part: "orca.pricingCache"},
		{Tool: "orca", Part: "orca.taskSessions"},
		{Tool: "orca", Part: "orca.sessions", Groups: []string{"2026/09"}},
	})
	// Only sessions last written over a day ago may go while Orca runs.
	for i, r := range res.Parts[:4] {
		if r.Skipped != "running" || r.Moved != 0 {
			t.Fatalf("part %d = %+v", i, r)
		}
	}
	for _, kept := range []string{"logs/orca.log", "summary_cache/a.json", "pricing-cache.json", "task-sessions/0b7c/state.json"} {
		if !fileExists(filepath.Join(root, kept)) {
			t.Fatalf("%s should stay while Orca runs", kept)
		}
	}
	if r := res.Parts[4]; r.Skipped != "" || r.Moved != 1 || fileExists(filepath.Join(root, "sessions/2026/09/03/session-1757000000000-a.jsonl")) {
		t.Fatalf("sessions while running = %+v", r)
	}
}

// zcodeFixture lays out ZCode's ~/.zcode and desktop Application Support folders
// with safe, optional, protected, and unknown files.
func zcodeFixture(t *testing.T) string {
	t.Helper()
	home := aiFixture(t)
	now := aiNow()
	old, recent := now.Add(-40*24*time.Hour), now.Add(-2*time.Hour)
	writeAt := func(base, rel string, size int, mod time.Time) {
		t.Helper()
		p := filepath.Join(home, base, rel)
		mustMkdir(t, filepath.Dir(p))
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel string, size int, mod time.Time) { writeAt(".zcode", rel, size, mod) }

	// Releases: 0.8.0 is old, 0.9.0 is current.
	write("lite/releases/0.8.0/bin/zcode-lite", 8192, old)
	write("lite/releases/0.9.0/bin/zcode-lite", 8192, old)
	if err := os.Symlink(filepath.Join(home, ".zcode/lite/releases/0.9.0"), filepath.Join(home, ".zcode/lite/current")); err != nil {
		t.Fatal(err)
	}

	// Safe parts under ~/.zcode.
	write("cli/rollout/model-io-1.jsonl", 4096, old)
	write("cli/debug/model-io-dev.jsonl", 4096, old)
	write("v2/dev/stdio-traffic/w1/latest.ndjson", 4096, old)
	write("v2/dev/zcode-stdio-tap.json", 200, old)
	write("v2/acp-traffic-proxy/trace.log", 4096, old)
	write("v2/acp-stream-diagnostics/stream.json", 4096, old)
	write("v2/logs/main.log", 4096, old)
	write("cli/log/cli.log", 4096, old)
	write("logs/app.log", 4096, old)
	write("v2/perf/startup.json", 4096, old)
	write("v2/crash/archive/dump-1.dmp", 4096, old)
	write("v2/crash/live/pending/current.dmp", 4096, recent)
	write("computer-use/run/helper.exit.log", 4096, old)
	write("computer-use/run/.tokens", 128, old)
	write("export-log/logs.zip", 4096, old)
	write("export-log-stage/tmp.txt", 4096, old)
	write("feedback/ticket.zip", 4096, old)
	write("cli/image-cache/s1/img.png", 4096, old)
	write("cli/pdf-cache/s1/doc.txt", 4096, old)
	write("editor-icon/icon.png", 4096, old)
	write("cache/misc.bin", 4096, old)
	write("v2/coding-plan-cache.json", 512, old)
	write("v2/bots-model-cache.json", 512, old)

	// Optional parts under ~/.zcode.
	write("cli/agents/sess_old/a1/transcript.jsonl", 8192, old)
	write("cli/agents/sess_old/a1/metadata.json", 512, old)
	write("cli/agents/sess_recent/a2/transcript.jsonl", 8192, old)
	write("cli/agents/sess_recent/a2/metadata.json", 512, recent)
	write("cli/agents/custom.md", 256, old)
	write("cli/exec/cmd-1.log", 4096, old)
	write("tmp/paste.txt", 4096, old)
	write("backup/old-copy/data.bin", 4096, old)
	write("v2/backup/snap.json", 4096, old)
	write("v2/migrations/001.sql", 4096, old)
	write("cli/db/backup/db.sqlite", 4096, old)
	write("cli/db/backups/db.sqlite", 4096, old)
	write("cli/db/db.sqlite.bak", 4096, old)
	write("v2/tasks-index.sqlite.bak", 4096, old)
	write("v2/foo.backup.json", 512, old)
	write("v2/setting.json.corrupt-1", 256, old)
	write("v2/config.json.pre-v2", 256, old)
	write("cli/config.json.bak-1", 256, old)

	// Protected parts under ~/.zcode.
	write("cli/db/db.sqlite", 8192, old)
	write("cli/db/db.sqlite-wal", 4096, old)
	write("cli/db/db.sqlite-shm", 4096, old)
	write("v2/tasks-index.sqlite", 8192, old)
	write("v2/tasks-index.sqlite-wal", 4096, old)
	write("v2/tasks-index.sqlite-shm", 4096, old)
	write("v2/sessions/h1/t1.json", 1024, old)
	write("v2/session-bindings/b1.json", 512, old)
	write("v2/checkpoints/cp1.json", 512, old)
	write("cli/artifacts/s1/patch.json", 4096, old)
	write("git-checkpoint-index/idx.json", 512, old)
	write("v2/credentials.json", 256, old)
	write("v2/setting.json", 256, old)
	write("v2/provider_config.json", 256, old)
	write("cli/config.json", 256, old)
	write("AGENTS.md", 256, old)
	write("cli/memories/projects/p1.md", 512, old)
	write("skills/mine/SKILL.md", 512, old)
	write("cli/plugins/cache/p/index.js", 4096, old)
	write("cli/workflows/wf1.json", 512, old)
	write("workspace/default/notes.txt", 1024, old)
	write("preinstalled-tools/rg", 4096, old)
	write("v2/certs/ca.pem", 512, old)
	write("security/trust.json", 256, old)
	write("worktrees/w1/README.md", 512, old)

	// Unknown entries under ~/.zcode.
	write("agent/legacy.json", 4096, old)
	write("cli/unknown-note.txt", 1024, old)

	// Desktop Electron root.
	desktop := "Library/Application Support/ZCode"
	writeAt(desktop, "session/Cache/data_0", 4096, old)
	writeAt(desktop, "session/Code Cache/js/idx", 4096, old)
	writeAt(desktop, "session/GPUCache/data_0", 4096, old)
	writeAt(desktop, "session/DawnGraphiteCache/data_0", 4096, old)
	writeAt(desktop, "session/DawnWebGPUCache/data_0", 4096, old)
	writeAt(desktop, "session/Partitions/zcode-embedded-browser/Cache/data_0", 4096, old)
	writeAt(desktop, "session/Partitions/zcode-embedded-browser/Code Cache/js/idx", 4096, old)
	writeAt(desktop, "session/Partitions/zcode-embedded-browser/GPUCache/data_0", 4096, old)
	writeAt(desktop, "session/Partitions/zcode-embedded-browser/Service Worker/CacheStorage/sw", 4096, old)
	writeAt(desktop, "session/Partitions/zcode-embedded-browser/Cookies", 1024, old)
	writeAt(desktop, "session/Local Storage/leveldb/000003.log", 1024, old)
	writeAt(desktop, "session/IndexedDB/db/000003.log", 1024, old)
	writeAt(desktop, "session/WebStorage/data", 1024, old)
	writeAt(desktop, "embedded-browser-site-permissions.json", 256, old)
	writeAt(desktop, "Preferences", 512, old)

	return home
}

func TestScanAIToolZCode(t *testing.T) {
	home := zcodeFixture(t)
	ctx := context.Background()
	res, err := (Cleaner{}).ScanAITool(ctx, "zcode")
	if err != nil {
		t.Fatal(err)
	}
	zcode := res.Tools[0]
	root := filepath.Join(home, ".zcode")
	desktop := filepath.Join(home, "Library/Application Support/ZCode")
	if !zcode.Installed || zcode.Running || zcode.Name != "ZCode" || zcode.Path != root || zcode.Size == 0 {
		t.Fatalf("zcode = %+v", zcode)
	}

	// Old releases keep current and count only 0.8.0; zcode.lite counts 0.9.0.
	rel := aiPart_(t, zcode, "zcode.oldReleases")
	if rel.Keep != "0.9.0" || !rel.RunSafe || len(rel.Groups) != 1 || rel.Groups[0].Key != "0.8.0" {
		t.Fatalf("oldReleases = %+v", rel)
	}
	lite := aiPart_(t, zcode, "zcode.lite")
	currentSize, _, _ := measureAI(ctx, filepath.Join(root, "lite/releases/0.9.0"), nil)
	if lite.Level != aiProtected || lite.Size != currentSize || lite.Files != 1 {
		t.Fatalf("lite = %+v, want %d bytes in 1 file", lite, currentSize)
	}

	// Subagent transcripts are optional + run-safe, matching both transcript files.
	sub := aiPart_(t, zcode, "zcode.subagentTranscripts")
	if sub.Level != aiOptional || !sub.RunSafe || sub.Files != 2 || sub.Size != 8192*2 {
		t.Fatalf("subagentTranscripts = %+v", sub)
	}

	// Desktop embedded-browser data excludes the 4 cache dirs and counts only Cookies.
	webData := aiPart_(t, zcode, "zcode.desktop.webData")
	if webData.Level != aiProtected || webData.Files != 1 || webData.Size != 1024 {
		t.Fatalf("desktop.webData = %+v", webData)
	}

	// Unknown parts cover uncovered entries in ~/.zcode and desktop root without double counting.
	for _, want := range []struct {
		id, path string
		files    int64
	}{
		{"unknown:cli", filepath.Join(root, "cli"), 4},
		{"unknown:agent", filepath.Join(root, "agent"), 1},
		{"unknown:desktop", desktop, 1},
	} {
		p := aiPart_(t, zcode, want.id)
		if p.Level != aiUnknown || p.Path != want.path || p.Files != want.files {
			t.Fatalf("%s = %+v, want path=%s files=%d", want.id, p, want.path, want.files)
		}
	}

	// Every file in both roots is accounted for in exactly one part.
	wantRoot, _, _ := measureAI(ctx, root, nil)
	wantDesktop, _, _ := measureAI(ctx, desktop, nil)
	var got int64
	for _, p := range zcode.Parts {
		got += p.Size
	}
	if got != wantRoot+wantDesktop {
		t.Fatalf("parts add up to %d, folders hold %d (%d + %d)", got, wantRoot+wantDesktop, wantRoot, wantDesktop)
	}
}

func TestCleanAIToolsZCode(t *testing.T) {
	home := zcodeFixture(t)
	ctx := context.Background()
	root := filepath.Join(home, ".zcode")
	desktop := filepath.Join(home, "Library/Application Support/ZCode")

	res, err := (Cleaner{}).CleanAITools(ctx, []AISelection{
		{Tool: "zcode", Part: "zcode.oldReleases", Groups: []string{"0.8.0"}},
		{Tool: "zcode", Part: "zcode.subagentTranscripts"},
		{Tool: "zcode", Part: "zcode.stdioTraffic"},
		{Tool: "zcode", Part: "zcode.crashArchive"},
		{Tool: "zcode", Part: "zcode.cuaLogs"},
		{Tool: "zcode", Part: "zcode.cliDbBackupFiles"},
		{Tool: "zcode", Part: "zcode.v2BackupFiles"},
		{Tool: "zcode", Part: "zcode.desktop.cache"},
		{Tool: "zcode", Part: "zcode.desktop.webCache"},
		{Tool: "zcode", Part: "zcode.desktop.webWorkers"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Old release moved, current release kept.
	if r := res.Parts[0]; r.Skipped != "" || r.Moved != 1 || fileExists(filepath.Join(root, "lite/releases/0.8.0")) || !fileExists(filepath.Join(root, "lite/releases/0.9.0/bin/zcode-lite")) {
		t.Fatalf("oldReleases clean = %+v", r)
	}
	// Subagent transcripts: sess_old cleaned, sess_recent kept due to metadata.json.
	if r := res.Parts[1]; r.Skipped != "" || r.Moved != 1 || r.Kept != 1 || fileExists(filepath.Join(root, "cli/agents/sess_old/a1/transcript.jsonl")) || !fileExists(filepath.Join(root, "cli/agents/sess_recent/a2/transcript.jsonl")) {
		t.Fatalf("subagentTranscripts clean = %+v", r)
	}
	for i := 2; i < len(res.Parts); i++ {
		if r := res.Parts[i]; r.Skipped != "" || r.Moved != 1 || len(r.Failed) != 0 {
			t.Fatalf("part %d (%s) = %+v", i, r.Part, r)
		}
	}

	// Protected files, sibling metadata, and embedded browser cookies must stay.
	for _, kept := range []string{
		filepath.Join(root, "v2/dev/zcode-stdio-tap.json"),
		filepath.Join(root, "v2/crash/live/pending/current.dmp"),
		filepath.Join(root, "computer-use/run/.tokens"),
		filepath.Join(root, "cli/agents/sess_old/a1/metadata.json"),
		filepath.Join(root, "cli/agents/custom.md"),
		filepath.Join(root, "cli/db/db.sqlite"),
		filepath.Join(root, "cli/db/db.sqlite-wal"),
		filepath.Join(root, "cli/db/db.sqlite-shm"),
		filepath.Join(root, "v2/tasks-index.sqlite"),
		filepath.Join(root, "v2/tasks-index.sqlite-wal"),
		filepath.Join(root, "v2/tasks-index.sqlite-shm"),
		filepath.Join(root, "v2/setting.json"),
		filepath.Join(root, "v2/credentials.json"),
		filepath.Join(root, "cli/plugins/cache/p/index.js"),
		filepath.Join(root, "cli/artifacts/s1/patch.json"),
		filepath.Join(root, "workspace/default/notes.txt"),
		filepath.Join(root, "worktrees/w1/README.md"),
		filepath.Join(desktop, "session/Partitions/zcode-embedded-browser/Cookies"),
	} {
		if !fileExists(kept) {
			t.Fatalf("protected/retained path missing after clean: %s", kept)
		}
	}

	// Protected, unknown, and escaping selections must be refused.
	refused, _ := (Cleaner{}).CleanAITools(ctx, []AISelection{
		{Tool: "zcode", Part: "zcode.cliDb"},
		{Tool: "zcode", Part: "zcode.credentials"},
		{Tool: "zcode", Part: "zcode.cliPlugins"},
		{Tool: "zcode", Part: "zcode.desktop.webData"},
		{Tool: "zcode", Part: "unknown:agent"},
		{Tool: "zcode", Part: "zcode.oldReleases", Groups: []string{"../current"}},
	})
	wantSkipped := []string{"blocked", "blocked", "blocked", "blocked", "unknown", "blocked"}
	for i, r := range refused.Parts {
		if r.Skipped != wantSkipped[i] || r.Moved != 0 {
			t.Fatalf("refused[%d] = %+v, want skipped=%s", i, r, wantSkipped[i])
		}
	}
}

func TestAITargetsZCodeSubagentRetention(t *testing.T) {
	for _, tc := range []struct {
		name, rel      string
		age            time.Duration
		transcriptAge  time.Duration
		unsafe         string
		wantKept       int64
		wantTargetSubs int
	}{
		{name: "old session cleaned", rel: "a1/metadata.json", age: 40 * 24 * time.Hour, transcriptAge: 40 * 24 * time.Hour, wantTargetSubs: 1},
		{name: "recent transcript kept", rel: "a1/metadata.json", age: 40 * 24 * time.Hour, transcriptAge: 2 * time.Hour, wantKept: 1},
		{name: "old transcript recent sibling kept", rel: "a1/metadata.json", age: 2 * time.Hour, transcriptAge: 40 * 24 * time.Hour, wantKept: 1},
		{name: "old transcript recent other agent in same session kept", rel: "a2/output.txt", age: 2 * time.Hour, transcriptAge: 40 * 24 * time.Hour, wantKept: 1},
		{name: "exact 24h boundary kept", rel: "a1/metadata.json", age: 24 * time.Hour, transcriptAge: 40 * 24 * time.Hour, wantKept: 1},
		{name: "just past 24h cleaned", rel: "a1/metadata.json", age: 24*time.Hour + time.Nanosecond, transcriptAge: 40 * 24 * time.Hour, wantTargetSubs: 1},
		{name: "future mtime kept", rel: "a1/metadata.json", age: -time.Hour, transcriptAge: 40 * 24 * time.Hour, wantKept: 1},
		{name: "symlink transcript kept", unsafe: "link", transcriptAge: 40 * 24 * time.Hour, wantKept: 1},
		{name: "directory named transcript kept", unsafe: "dir", transcriptAge: 40 * 24 * time.Hour, wantKept: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			setHome(t, home)
			now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.Local)
			savedNow := aiNow
			aiNow = func() time.Time { return now }
			t.Cleanup(func() { aiNow = savedNow })

			root := filepath.Join(home, ".zcode")
			sessDir := filepath.Join(root, "cli", "agents", "sess_1")
			transcript := filepath.Join(sessDir, "a1", "transcript.jsonl")
			mustMkdir(t, filepath.Dir(transcript))

			switch tc.unsafe {
			case "link":
				target := filepath.Join(home, "outside.jsonl")
				if err := os.WriteFile(target, []byte("{}"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, transcript); err != nil {
					t.Fatal(err)
				}
			case "dir":
				mustMkdir(t, transcript)
			default:
				if err := os.WriteFile(transcript, []byte("{}"), 0o644); err != nil {
					t.Fatal(err)
				}
				modT := now.Add(-tc.transcriptAge)
				if err := os.Chtimes(transcript, modT, modT); err != nil {
					t.Fatal(err)
				}
				other := filepath.Join(sessDir, tc.rel)
				mustMkdir(t, filepath.Dir(other))
				if err := os.WriteFile(other, []byte("{}"), 0o644); err != nil {
					t.Fatal(err)
				}
				modO := now.Add(-tc.age)
				if err := os.Chtimes(other, modO, modO); err != nil {
					t.Fatal(err)
				}
			}

			tool, part, ok := findAIPart("zcode", "zcode.subagentTranscripts")
			if !ok {
				t.Fatal("missing zcode.subagentTranscripts part")
			}
			targets, kept, err := aiTargets(root, tool, part, nil)
			if err != nil || kept != tc.wantKept || len(targets) != tc.wantTargetSubs {
				t.Fatalf("targets=%v kept=%d err=%v; want kept=%d targets=%d", targets, kept, err, tc.wantKept, tc.wantTargetSubs)
			}
		})
	}
}

func TestCleanAIToolsZCodeRunning(t *testing.T) {
	home := zcodeFixture(t)
	root := filepath.Join(home, ".zcode")
	for _, cmd := range []string{
		"/Applications/ZCode.app/Contents/MacOS/ZCode\n",
		"/Applications/ZCode Preview.app/Contents/MacOS/ZCode Preview\n",
		"/usr/local/bin/zcode --resume\n",
		"zcode-cli\n",
		"node /Applications/ZCode.app/Contents/Resources/glm/zcode.cjs app-server --stdio\n",
	} {
		aiProcesses = func() (string, error) { return cmd, nil }
		running := aiRunning()
		if !running["zcode"] || running["claude"] || running["codex"] || running["orca"] {
			t.Fatalf("cmd %q running = %v", cmd, running)
		}
	}
	aiProcesses = func() (string, error) {
		return "/Applications/ZCode.app/Contents/MacOS/ZCode\n", nil
	}
	res, err := (Cleaner{}).CleanAITools(context.Background(), []AISelection{
		{Tool: "zcode", Part: "zcode.v2Logs"},
		{Tool: "zcode", Part: "zcode.backups"},
		{Tool: "zcode", Part: "zcode.desktop.cache"},
		{Tool: "zcode", Part: "zcode.oldReleases", Groups: []string{"0.8.0"}},
		{Tool: "zcode", Part: "zcode.subagentTranscripts"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if res.Parts[i].Skipped != "running" || res.Parts[i].Moved != 0 {
			t.Fatalf("non-runsafe part %d = %+v", i, res.Parts[i])
		}
	}
	if r := res.Parts[3]; r.Skipped != "" || r.Moved != 1 || fileExists(filepath.Join(root, "lite/releases/0.8.0")) {
		t.Fatalf("oldReleases while running = %+v", r)
	}
	if r := res.Parts[4]; r.Skipped != "" || r.Moved != 1 || r.Kept != 1 || !fileExists(filepath.Join(root, "cli/agents/sess_recent/a2/transcript.jsonl")) {
		t.Fatalf("subagentTranscripts while running = %+v", r)
	}
}

func TestMeasureAICountsHardLinksOnce(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "a", "traex")
	mustMkdir(t, filepath.Dir(bin))
	if err := os.WriteFile(bin, make([]byte, 64*1024), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"apply_patch", "applypatch"} {
		if err := os.Link(bin, filepath.Join(dir, "a", name)); err != nil {
			t.Fatal(err)
		}
	}
	size, files, _ := measureAI(context.Background(), dir, nil)
	if files != 3 || size > 64*1024 {
		t.Fatalf("size = %d, files = %d", size, files)
	}
}

// aiHasPart reports whether tool lists the part id.
func aiHasPart(tool AITool, id string) bool {
	return slices.ContainsFunc(tool.Parts, func(p AIPart) bool { return p.ID == id })
}

// TestScanAIToolListsWorktrees: Claude Code's page lists the worktrees its
// agents made as one sensitive part, a group each, largest first. They live
// in the repositories, so the tool's size leaves them out.
func TestScanAIToolListsWorktrees(t *testing.T) {
	home := aiFixture(t)
	git, repo := wtRepoIn(t, home)
	stubWorktreeUse(t, nil, nil)
	small := addWorktree(t, git, repo, "agent-a", "agent-a")
	large := addWorktree(t, git, repo, "agent-b", "agent-b")
	writeFile(t, filepath.Join(large, "big.bin"), 64*1024)
	ctx := context.Background()
	all, err := (Cleaner{}).ScanAITools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	res, err := (Cleaner{}).ScanAITool(ctx, "claude")
	if err != nil {
		t.Fatal(err)
	}
	claude := res.Tools[0]
	p := aiPart_(t, claude, "claude.worktrees")
	if p.Level != aiSensitive || !p.Worktrees || !p.RunSafe || p.Running || p.Path != "" || p.Files != 2 || len(p.Groups) != 2 {
		t.Fatalf("part = %+v", p)
	}
	b, a := p.Groups[0], p.Groups[1]
	if b.Key != large || b.Path != large || b.Label != "agent-b" || b.Count != 1 || b.Repo != repo || b.Branch != "agent-b" || b.State != wtDirty || b.Changes != 1 || a.Key != small || a.State != wtClean {
		t.Fatalf("groups = %+v", p.Groups)
	}
	if b.Size <= a.Size || p.Size != a.Size+b.Size || p.Last != max(a.Last, b.Last) || p.Last == 0 {
		t.Fatalf("part = %+v", p)
	}
	without := aiTool_(t, all, "claude")
	if aiHasPart(without, "claude.worktrees") || claude.Size != without.Size {
		t.Fatalf("size %d, %d without worktrees", claude.Size, without.Size)
	}
}

// TestScanAIToolsLeavesWorktreesOut: the AI space page keeps Codex's
// worktrees folder as an unknown part; Codex's own page lists the worktrees
// in it instead.
func TestScanAIToolsLeavesWorktreesOut(t *testing.T) {
	home := aiFixture(t)
	git, repo := wtRepoIn(t, home)
	stubWorktreeUse(t, nil, nil)
	wt := filepath.Join(home, ".codex", "worktrees", "ab12", "app")
	gitIn(t, git, repo, "worktree", "add", "-q", "-b", "codex-1", wt, "main")
	ctx := context.Background()
	all, err := (Cleaner{}).ScanAITools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if codex := aiTool_(t, all, "codex"); !aiHasPart(codex, "unknown:worktrees") || aiHasPart(codex, "codex.worktrees") {
		t.Fatalf("AI space parts = %+v", codex.Parts)
	}
	one, err := (Cleaner{}).ScanAITool(ctx, "codex")
	if err != nil {
		t.Fatal(err)
	}
	codex := one.Tools[0]
	p := aiPart_(t, codex, "codex.worktrees")
	if aiHasPart(codex, "unknown:worktrees") || p.Path != filepath.Join(home, ".codex", "worktrees") || p.RunSafe || len(p.Groups) != 1 || p.Groups[0].Key != wt || p.Groups[0].Branch != "codex-1" {
		t.Fatalf("part = %+v", p)
	}
}

// TestCleanAIToolsWorktrees: a selection names each worktree by the path a
// scan found and the state the user saw. Codex's worktrees go only while
// Codex is not running; Claude Code's go while it runs too.
func TestCleanAIToolsWorktrees(t *testing.T) {
	home := aiFixture(t)
	git, repo := wtRepoIn(t, home)
	stubWorktreeUse(t, nil, nil)
	stubUsage(t, &usageGuard{running: map[string]bool{}})
	first := addWorktree(t, git, repo, "agent-a", "agent-a")
	second := addWorktree(t, git, repo, "agent-b", "agent-b")
	codex := filepath.Join(home, ".codex", "worktrees", "ab12", "app")
	gitIn(t, git, repo, "worktree", "add", "-q", "-b", "codex-1", codex, "main")
	clean := func(sel AISelection) AIPartResult {
		t.Helper()
		res, err := (Cleaner{}).CleanAITools(context.Background(), []AISelection{sel})
		if err != nil {
			t.Fatal(err)
		}
		return res.Parts[0]
	}
	if r := clean(AISelection{Tool: "claude", Part: "claude.worktrees", Groups: []string{first}, Seen: []string{wtClean}}); r.Skipped != "" || r.Moved != 1 || r.Freed == 0 || len(r.Failed) != 0 || exists(first) || !trashed(home, "agent-a") {
		t.Fatalf("result = %+v", r)
	}
	if r := clean(AISelection{Tool: "claude", Part: "claude.worktrees", Groups: []string{second}}); r.Skipped != "blocked" || !exists(second) {
		t.Fatalf("without what the user saw: %+v", r)
	}
	// A folder the scan did not find as a worktree is not taken on the page's word.
	other := filepath.Join(home, "work", "app")
	if r := clean(AISelection{Tool: "claude", Part: "claude.worktrees", Groups: []string{other}, Seen: []string{wtClean}}); r.Moved != 0 || len(r.Failed) != 1 || !strings.HasSuffix(r.Failed[0], ": "+wtFailChanged) || !exists(other) {
		t.Fatalf("a folder that is not a worktree: %+v", r)
	}
	aiProcesses = func() (string, error) { return "/opt/homebrew/bin/codex exec hi\n", nil }
	if r := clean(AISelection{Tool: "codex", Part: "codex.worktrees", Groups: []string{codex}, Seen: []string{wtClean}}); r.Skipped != "running" || !exists(codex) {
		t.Fatalf("while Codex runs: %+v", r)
	}
	aiProcesses = func() (string, error) { return "/Users/me/.local/bin/claude --resume\n", nil }
	if r := clean(AISelection{Tool: "claude", Part: "claude.worktrees", Groups: []string{second}, Seen: []string{wtClean}}); r.Skipped != "" || r.Moved != 1 || exists(second) {
		t.Fatalf("while Claude Code runs: %+v", r)
	}
}

// TestCleanAIToolsWorktreesJudgeOnlyTheSelected: a clean checks each key
// against a listing of the worktrees, and judges only the selected ones,
// each once.
func TestCleanAIToolsWorktreesJudgeOnlyTheSelected(t *testing.T) {
	home := aiFixture(t)
	git, repo := wtRepoIn(t, home)
	stubWorktreeUse(t, nil, nil)
	stubUsage(t, &usageGuard{running: map[string]bool{}})
	chosen := addWorktree(t, git, repo, "agent-a", "agent-a")
	other := addWorktree(t, git, repo, "agent-b", "agent-b")
	saved := worktreeGit
	var mu sync.Mutex
	statuses := map[string]int{} // git status runs, by worktree
	worktreeGit = func(ctx context.Context, git string, args []string, limit time.Duration) (string, error) {
		if len(args) > 1 && args[0] == "-C" && slices.Contains(args, "status") {
			mu.Lock()
			statuses[args[1]]++
			mu.Unlock()
		}
		return saved(ctx, git, args, limit)
	}
	t.Cleanup(func() { worktreeGit = saved })
	res, err := (Cleaner{}).CleanAITools(context.Background(), []AISelection{{Tool: "claude", Part: "claude.worktrees", Groups: []string{chosen}, Seen: []string{wtClean}}})
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Parts[0]; r.Moved != 1 || exists(chosen) || !exists(other) || statuses[chosen] != 1 || statuses[other] != 0 {
		t.Fatalf("result = %+v, git status ran %v", r, statuses)
	}
}

// TestCleanAIToolsWorktreesCancelled: a clean cancelled before a worktree
// moves leaves it and the ones after it as they are, none of them failed.
func TestCleanAIToolsWorktreesCancelled(t *testing.T) {
	home := aiFixture(t)
	git, repo := wtRepoIn(t, home)
	stubWorktreeUse(t, nil, nil)
	stubUsage(t, &usageGuard{running: map[string]bool{}})
	first := addWorktree(t, git, repo, "agent-a", "agent-a")
	second := addWorktree(t, git, repo, "agent-b", "agent-b")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	saved := worktreeGit
	var mu sync.Mutex
	var judged []string
	// The clean is cancelled while it judges the first worktree again.
	worktreeGit = func(gitCtx context.Context, git string, args []string, limit time.Duration) (string, error) {
		if len(args) > 1 && args[0] == "-C" {
			mu.Lock()
			judged = append(judged, args[1])
			mu.Unlock()
			cancel()
		}
		return saved(gitCtx, git, args, limit)
	}
	t.Cleanup(func() { worktreeGit = saved })
	res, _ := (Cleaner{}).CleanAITools(ctx, []AISelection{{Tool: "claude", Part: "claude.worktrees", Groups: []string{first, second}, Seen: []string{wtClean, wtClean}}})
	if len(res.Parts) != 1 {
		t.Fatalf("result = %+v", res)
	}
	if r := res.Parts[0]; r.Moved != 0 || r.Kept != 0 || len(r.Failed) != 0 || !exists(filepath.Join(first, "README.md")) || !exists(filepath.Join(second, "README.md")) || !slices.Equal(judged, []string{first}) {
		t.Fatalf("result = %+v, judged %v", r, judged)
	}
}

// TestCleanAIToolsWorktreeInUse: a worktree holding a file a process has
// open is kept; the rest of the selection goes.
func TestCleanAIToolsWorktreeInUse(t *testing.T) {
	home := aiFixture(t)
	git, repo := wtRepoIn(t, home)
	stubWorktreeUse(t, nil, nil)
	busy := addWorktree(t, git, repo, "agent-a", "agent-a")
	idle := addWorktree(t, git, repo, "agent-b", "agent-b")
	stubUsage(t, &usageGuard{open: []string{strings.ToLower(resolvePath(filepath.Join(busy, "README.md")))}})
	res, err := (Cleaner{}).CleanAITools(context.Background(), []AISelection{{Tool: "claude", Part: "claude.worktrees", Groups: []string{busy, idle}, Seen: []string{wtClean, wtClean}}})
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Parts[0]; r.Moved != 1 || r.Kept != 1 || r.Skipped != "" || len(r.Failed) != 0 || r.Freed == 0 || res.Freed != r.Freed || !exists(busy) || exists(idle) || !trashed(home, "agent-b") {
		t.Fatalf("result = %+v", res)
	}
}

func TestScanAndCleanOpenCode(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	// Outside XDG overrides must be ignored; unset overrides fallback cleanly inside home.
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	savedPs, savedNow := aiProcesses, aiNow
	aiProcesses = func() (string, error) { return "/bin/zsh\n", nil }
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.Local)
	aiNow = func() time.Time { return now }
	t.Cleanup(func() { aiProcesses, aiNow = savedPs, savedNow })

	old := now.Add(-10 * 24 * time.Hour)
	write := func(rel string, size int) string {
		t.Helper()
		p := filepath.Join(home, rel)
		mustMkdir(t, filepath.Dir(p))
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, old, old)
		return p
	}
	dataRoot := filepath.Join(home, ".local/share/opencode")
	cacheRoot := filepath.Join(home, ".cache/opencode")
	stateRoot := filepath.Join(home, ".local/state/opencode")
	configRoot := filepath.Join(home, ".config/opencode")

	write(".local/share/opencode/log/opencode.log", 2048)
	write(".local/share/opencode/tool-output/tool_1", 4096)
	write(".local/share/opencode/snapshot/s1.bin", 8192)
	write(".local/share/opencode/opencode.db", 16384)
	write(".local/share/opencode/auth.json", 512)
	write(".local/share/opencode/mcp-auth.json", 256)
	write(".local/share/opencode/custom-extra.txt", 1024)
	write(".cache/opencode/models.json", 4096)
	write(".cache/opencode/browser-exports/exp1.json", 2048)
	write(".cache/opencode/node_modules/pkg/index.js", 8192)
	write(".cache/opencode/bin/lsp", 4096)
	write(".local/state/opencode/prompt-history.jsonl", 2048)
	write(".local/state/opencode/kv.json", 256)
	write(".config/opencode/opencode.jsonc", 512)
	write(".config/opencode/skills/my-skill/SKILL.md", 1024)

	ctx := context.Background()
	res, err := (Cleaner{}).ScanAITool(ctx, "opencode")
	if err != nil {
		t.Fatal(err)
	}
	oc := res.Tools[0]
	if !oc.Installed || oc.Name != "OpenCode" || oc.Path != dataRoot {
		t.Fatalf("opencode = %+v", oc)
	}
	if p := aiPart_(t, oc, "opencode.logs"); p.Level != aiSafe || !p.RunSafe {
		t.Fatalf("logs = %+v", p)
	}
	if p := aiPart_(t, oc, "opencode.snapshots"); p.Level != aiOptional {
		t.Fatalf("snapshots = %+v", p)
	}
	if p := aiPart_(t, oc, "opencode.database"); p.Level != aiProtected {
		t.Fatalf("database = %+v", p)
	}
	if p := aiPart_(t, oc, "unknown:custom-extra.txt"); p.Level != aiUnknown || p.Files != 1 {
		t.Fatalf("unknown = %+v", p)
	}

	// Verify zero double counting across all 4 roots.
	var want, got int64
	for _, r := range []string{dataRoot, cacheRoot, stateRoot, configRoot} {
		s, _, _ := measureAI(ctx, r, nil)
		want += s
	}
	for _, p := range oc.Parts {
		got += p.Size
	}
	if got != want {
		t.Fatalf("opencode parts sum = %d, roots hold %d", got, want)
	}

	// Clean safe and optional parts; protected and unknown stay intact.
	cleanRes, err := (Cleaner{}).CleanAITools(ctx, []AISelection{
		{Tool: "opencode", Part: "opencode.logs"},
		{Tool: "opencode", Part: "opencode.toolOutput"},
		{Tool: "opencode", Part: "opencode.modelsCache"},
		{Tool: "opencode", Part: "opencode.promptHistory"},
		{Tool: "opencode", Part: "opencode.database"},
		{Tool: "opencode", Part: "opencode.config"},
		{Tool: "opencode", Part: "unknown:custom-extra.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if r := cleanRes.Parts[i]; r.Skipped != "" || r.Moved == 0 {
			t.Fatalf("clean[%d] = %+v", i, r)
		}
	}
	if cleanRes.Parts[4].Skipped != "blocked" || cleanRes.Parts[5].Skipped != "blocked" || cleanRes.Parts[6].Skipped != "unknown" {
		t.Fatalf("protected/unknown results = %+v", cleanRes.Parts[4:])
	}
	if fileExists(filepath.Join(dataRoot, "tool-output/tool_1")) || !fileExists(filepath.Join(dataRoot, "opencode.db")) || !fileExists(filepath.Join(configRoot, "opencode.jsonc")) {
		t.Fatal("opencode clean violated protection guarantees")
	}
}

func TestScanAndCleanAgy(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	savedPs, savedNow := aiProcesses, aiNow
	aiProcesses = func() (string, error) { return "/bin/zsh\n", nil }
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.Local)
	aiNow = func() time.Time { return now }
	t.Cleanup(func() { aiProcesses, aiNow = savedPs, savedNow })

	old := now.Add(-45 * 24 * time.Hour) // 2026-09
	recent := now.Add(-2 * time.Hour)    // 2026-10
	sameMonthOld := now.Add(-10 * 24 * time.Hour)
	write := func(rel string, size int, mod time.Time) string {
		t.Helper()
		p := filepath.Join(home, rel)
		mustMkdir(t, filepath.Dir(p))
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, mod, mod)
		return p
	}
	root := filepath.Join(home, ".gemini/antigravity-cli")
	write(".gemini/antigravity-cli/brain/conv-sept/.system_generated/logs/transcript.jsonl", 8192, old)
	write(".gemini/antigravity-cli/brain/conv-oct-old/task.md", 4096, sameMonthOld)
	write(".gemini/antigravity-cli/brain/conv-oct-live/task.md", 4096, recent)
	write(".gemini/antigravity-cli/logs/agy.log", 2048, old)
	write(".gemini/antigravity-cli/cache/meta.json", 1024, old)
	write(".gemini/antigravity-cli/mcp/server.json", 2048, old)
	write(".gemini/antigravity-cli/settings.json", 512, old)
	write(".gemini/antigravity-cli/conversation_summaries.db", 4096, old)
	write(".gemini/antigravity-cli/skills/custom/SKILL.md", 1024, old)
	write(".gemini/antigravity-cli/extra/note.txt", 512, old)

	ctx := context.Background()
	res, err := (Cleaner{}).ScanAITool(ctx, "agy")
	if err != nil {
		t.Fatal(err)
	}
	agy := res.Tools[0]
	if !agy.Installed || agy.Name != "Antigravity CLI" || agy.Path != root {
		t.Fatalf("agy = %+v", agy)
	}
	convs := aiPart_(t, agy, "agy.conversations")
	if convs.Level != aiSensitive || !convs.RunSafe || len(convs.Groups) != 2 {
		t.Fatalf("convs = %+v", convs)
	}
	if convs.Groups[0].Key != "2026/10" || convs.Groups[0].Count != 2 || convs.Groups[0].Recent != 1 {
		t.Fatalf("2026/10 group = %+v", convs.Groups[0])
	}
	if convs.Groups[1].Key != "2026/09" || convs.Groups[1].Count != 1 || convs.Groups[1].Recent != 0 {
		t.Fatalf("2026/09 group = %+v", convs.Groups[1])
	}
	wantRoot, _, _ := measureAI(ctx, root, nil)
	var got int64
	for _, p := range agy.Parts {
		got += p.Size
	}
	if got != wantRoot {
		t.Fatalf("agy parts sum = %d, root holds %d", got, wantRoot)
	}

	// Running agy skips cache/mcpCache, but still cleans RunSafe logs and old conversations (keeping live one!).
	aiProcesses = func() (string, error) { return "/usr/local/bin/agy --headless\n", nil }
	cleanRes, err := (Cleaner{}).CleanAITools(ctx, []AISelection{
		{Tool: "agy", Part: "agy.cache"},
		{Tool: "agy", Part: "agy.logs"},
		{Tool: "agy", Part: "agy.conversations", Groups: []string{"2026/10", "2026/09"}},
		{Tool: "agy", Part: "agy.conversations", Groups: []string{"../escape"}},
		{Tool: "agy", Part: "agy.summaries"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cleanRes.Parts[0].Skipped != "running" || cleanRes.Parts[1].Skipped != "" || cleanRes.Parts[1].Moved != 1 {
		t.Fatalf("running behavior = %+v", cleanRes.Parts[:2])
	}
	if r := cleanRes.Parts[2]; r.Skipped != "" || r.Moved != 2 || r.Kept != 1 {
		t.Fatalf("conversations clean = %+v", r)
	}
	if cleanRes.Parts[3].Skipped != "blocked" || cleanRes.Parts[4].Skipped != "running" {
		t.Fatalf("blocked/running selections = %+v", cleanRes.Parts[3:])
	}
	aiProcesses = func() (string, error) { return "/bin/zsh\n", nil }
	blockedRes, err := (Cleaner{}).CleanAITools(ctx, []AISelection{
		{Tool: "agy", Part: "agy.summaries"},
		{Tool: "agy", Part: "agy.settings"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if blockedRes.Parts[0].Skipped != "blocked" || blockedRes.Parts[1].Skipped != "blocked" {
		t.Fatalf("protected selections = %+v", blockedRes.Parts)
	}
	if fileExists(filepath.Join(root, "brain/conv-sept")) || fileExists(filepath.Join(root, "brain/conv-oct-old")) {
		t.Fatal("old agy conversations should have moved to Trash")
	}
	if !fileExists(filepath.Join(root, "brain/conv-oct-live/task.md")) || !fileExists(filepath.Join(root, "settings.json")) {
		t.Fatal("recent agy conversation or settings.json should stay intact")
	}
}
