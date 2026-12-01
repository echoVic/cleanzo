package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"
)

// ---------------------------------------------------------------------------
// AI coding tools: Claude Code and Codex
// ---------------------------------------------------------------------------
//
// Both tools keep their data in a dot folder in the home folder. Some of it
// regrows by itself (logs, caches, old releases); some of it is the user's
// own history (session transcripts). The page lists every part with its size
// and a safety level, and cleaning only ever moves things to the Trash.
//
// The safety levels, from most to least protected:
//
//   protected  settings, sign-in, skills, plugins, the version in use;
//              never offered
//   sensitive  conversation history, offered per project or month with the
//              last 24 hours left alone, and the agents' worktrees, offered
//              one by one; never preselected
//   optional   regrows or loses little (prompt history, file snapshots,
//              generated images); offered, not preselected
//   safe       logs, caches, leftovers, old releases; preselected
//
// Parts a tool adds later than this table show up as "unknown": listed with
// their size so nothing is hidden, but never offered for cleaning.

// AI tool part kinds and safety levels.
const (
	aiSafe      = "safe"
	aiOptional  = "optional"
	aiSensitive = "sensitive"
	aiProtected = "protected"
	aiUnknown   = "unknown"
)

// aiRecent is how recent a session's or conversation database family's last
// write must be for it to be left alone: the user may still be in it.
const aiRecent = 24 * time.Hour

// aiPart is one known part of a tool's folder.
type aiPart struct {
	ID    string // stable id, used in i18n and selections
	Path  string // relative to the tool's folder; a trailing / means a folder
	Glob  bool   // Path is a glob pattern (several files)
	Level string
	// Sessions splits a sensitive folder into groups the user picks from.
	Sessions string // "claude-projects" or "codex-months"; "" for none
	// Releases keeps the release a "current" link points to and offers the rest.
	Releases bool
	// RunSafe parts may be cleaned while the tool runs: a running tool does
	// not use old releases, sessions it last wrote over a day ago, or
	// leftovers of earlier writes. Open files are still left alone.
	RunSafe bool
	// Root names the tool's folder the part lives in: "" for Home, or the
	// Key of one of the tool's Roots.
	Root string
	// Entries parts are cleaned entry by entry, so the ones in use stay
	// (the log folder of the IDE's current run).
	Entries bool
}

// aiTool describes one AI coding tool.
type aiTool struct {
	ID      string
	Name    string
	Home    string   // folder in the home folder; "" when it has none on this platform
	Process []string // command fragments that mean the tool is running
	Parts   []aiPart
	// Roots are more folders of the same tool, kept by another app of it
	// (TRAE's IDE next to its CLI).
	Roots     []aiRoot
	Apps      []aiApp
	Worktrees string // where its agents keep worktrees: "claude" (<repo>/.claude/worktrees/*), "codex" (<Home>/worktrees/*/*); "" for none
}

// aiRoot is one more folder of a tool.
type aiRoot struct {
	Key string
	// Dirs lists where the folder may be; the first one that exists is used.
	Dirs func() []string
	// App names the tool's other app that uses the folder ("ide"); ""
	// means the tool's own.
	App string
}

// aiApp is a tool's other app, with its own running state.
type aiApp struct {
	Key     string
	Process []string
}

// aiTools is the table of supported tools. Paths come from the tools' own
// documentation and source, and were checked against real installs.
var aiTools = []aiTool{
	{
		ID: "claude", Name: "Claude Code", Home: ".claude",
		// The CLI runs as "claude"; editors and other apps embed it as claude-code-*.
		Process: []string{"/claude ", "/claude\n", "claude-code"},
		Parts: []aiPart{
			{ID: "claude.sessions", Path: "projects/", Level: aiSensitive, Sessions: "claude-projects", RunSafe: true},
			{ID: "claude.fileHistory", Path: "file-history/", Level: aiOptional},
			{ID: "claude.promptHistory", Path: "history.jsonl", Level: aiOptional},
			{ID: "claude.debug", Path: "debug/", Level: aiSafe},
			{ID: "claude.telemetry", Path: "telemetry/", Level: aiSafe},
			{ID: "claude.pasteCache", Path: "paste-cache/", Level: aiSafe},
			{ID: "claude.shellSnapshots", Path: "shell-snapshots/", Level: aiSafe},
			{ID: "claude.cache", Path: "cache/", Level: aiSafe},
			{ID: "claude.statsig", Path: "statsig/", Level: aiSafe},
			{ID: "claude.plugins", Path: "plugins/", Level: aiProtected},
			{ID: "claude.skills", Path: "skills/", Level: aiProtected},
			{ID: "claude.backups", Path: "backups/", Level: aiProtected},
			{ID: "claude.todos", Path: "todos/", Level: aiProtected},
			{ID: "claude.settings", Path: "settings.json", Level: aiProtected},
			{ID: "claude.settingsLocal", Path: "settings.local.json", Level: aiProtected},
			{ID: "claude.memory", Path: "CLAUDE.md", Level: aiProtected},
			{ID: "claude.credentials", Path: ".credentials.json", Level: aiProtected},
		},
		Worktrees: "claude",
	},
	{
		ID: "codex", Name: "Codex", Home: ".codex",
		Process: []string{"/codex ", "/codex\n", "codex app-server", "app-server-daemon", "Codex.app/"},
		Parts: []aiPart{
			{ID: "codex.sessions", Path: "sessions/", Level: aiSensitive, Sessions: "codex-months", RunSafe: true},
			{ID: "codex.oldReleases", Path: "packages/app-server-daemon/releases/", Level: aiSafe, Releases: true, RunSafe: true},
			{ID: "codex.pluginCache", Path: "plugins/cache/", Level: aiSafe},
			{ID: "codex.logs", Path: "logs_*.sqlite*", Glob: true, Level: aiSafe},
			{ID: "codex.log", Path: "log/", Level: aiSafe},
			{ID: "codex.cache", Path: "cache/", Level: aiSafe},
			{ID: "codex.tmp", Path: "..codex-*.tmp-*", Glob: true, Level: aiSafe, RunSafe: true},
			{ID: "codex.tmpDir", Path: ".tmp/", Level: aiOptional},
			{ID: "codex.images", Path: "generated_images/", Level: aiOptional},
			{ID: "codex.computerUse", Path: "computer-use/", Level: aiOptional},
			{ID: "codex.threads", Path: "thread_history_*.sqlite*", Glob: true, Level: aiProtected},
			{ID: "codex.state", Path: "state_*.sqlite*", Glob: true, Level: aiProtected},
			{ID: "codex.archived", Path: "archived_sessions/", Level: aiProtected},
			{ID: "codex.plugins", Path: "plugins/", Level: aiProtected},
			{ID: "codex.packages", Path: "packages/", Level: aiProtected},
			{ID: "codex.skills", Path: "skills/", Level: aiProtected},
			{ID: "codex.config", Path: "config.toml", Level: aiProtected},
			{ID: "codex.auth", Path: "auth.json", Level: aiProtected},
			{ID: "codex.memory", Path: "AGENTS.md", Level: aiProtected},
		},
		Worktrees: "codex",
	},
	{
		// One page for TRAE: the CLI keeps ~/.trae, the IDE (an Electron app,
		// "Trae CN" in China) keeps its data, caches and extensions elsewhere.
		ID:      "trae",
		Name:    "TRAE",
		Home:    ".trae",
		Process: []string{"/trae ", "/trae\n", "traex", "trae-cli"},
		Roots: []aiRoot{
			{Key: "ide", Dirs: traeIDEData, App: "ide"},
			{Key: "ideHome", Dirs: traeIDEHome, App: "ide"},
			{Key: "ideCache", Dirs: traeIDECaches, App: "ide"},
		},
		// Every process of the IDE, helpers and updater included, runs from
		// inside its app.
		Apps: []aiApp{{Key: "ide", Process: []string{"Trae CN.app/", "Trae.app/", "/trae cn.exe", "/trae.exe"}}},
		Parts: []aiPart{
			// CLI
			{ID: "trae.sessions", Path: "cli/sessions/", Level: aiSensitive, Sessions: "trae-projects", RunSafe: true},
			{ID: "trae.history", Path: "cli/history.jsonl", Level: aiOptional},
			{ID: "trae.logs", Path: "cli/log/", Level: aiSafe},
			{ID: "trae.sqliteLogs", Path: "cli/logs_*.sqlite*", Glob: true, Level: aiSafe},
			{ID: "trae.tmp", Path: ".tmp/", Level: aiSafe},
			{ID: "trae.tmpAlt", Path: "tmp/", Level: aiSafe},
			{ID: "trae.computerUse", Path: "computer-use/", Level: aiOptional},
			{ID: "trae.tasks", Path: "tasks/", Level: aiOptional},
			{ID: "trae.pluginCache", Path: "plugins/cache/", Level: aiSafe},
			{ID: "trae.threads", Path: "cli/thread_history_*.sqlite*", Glob: true, Level: aiProtected},
			{ID: "trae.state", Path: "cli/state_*.sqlite*", Glob: true, Level: aiProtected},
			{ID: "trae.memories", Path: "cli/memories/", Level: aiProtected},
			{ID: "trae.skills", Path: "skills/", Level: aiProtected},
			{ID: "trae.plugins", Path: "plugins/", Level: aiProtected},
			{ID: "trae.extensions", Path: "extensions/", Level: aiProtected},
			{ID: "trae.config", Path: "traecli.toml", Level: aiProtected},
			{ID: "trae.auth", Path: "cli/auth.json", Level: aiProtected},
			// IDE: Electron data. The agent keeps every conversation in one
			// encrypted database, so it can only go whole.
			{ID: "trae.ide.chats", Root: "ide", Path: "ModularData/ai-agent/database.db*", Glob: true, Level: aiSensitive},
			{ID: "trae.ide.snapshots", Root: "ide", Path: "ModularData/ai-agent/snapshot/", Level: aiOptional},
			{ID: "trae.ide.codeIndex", Root: "ide", Path: "ModularData/ckg_server/", Level: aiOptional},
			{ID: "trae.ide.logs", Root: "ide", Path: "logs/", Level: aiSafe, Entries: true, RunSafe: true},
			{ID: "trae.ide.cachedData", Root: "ide", Path: "CachedData/", Level: aiSafe},
			{ID: "trae.ide.cache", Root: "ide", Path: "Cache/", Level: aiSafe},
			{ID: "trae.ide.webCache", Root: "ide", Path: "Partitions/trae-webview/Cache/", Level: aiSafe},
			{ID: "trae.ide.webCodeCache", Root: "ide", Path: "Partitions/trae-webview/Code Cache/", Level: aiSafe},
			{ID: "trae.ide.webWorkers", Root: "ide", Path: "Partitions/trae-webview/Service Worker/CacheStorage/", Level: aiOptional},
			{ID: "trae.ide.webData", Root: "ide", Path: "Partitions/", Level: aiProtected},
			{ID: "trae.ide.user", Root: "ide", Path: "User/", Level: aiProtected},
			{ID: "trae.ide.storage", Root: "ide", Path: "WebStorage/", Level: aiProtected},
			// IDE: the home folder.
			{ID: "trae.ide.screenshots", Root: "ideHome", Path: "trae-browser-screenshots/", Level: aiOptional},
			{ID: "trae.ide.extensions", Root: "ideHome", Path: "extensions/", Level: aiProtected},
			{ID: "trae.ide.plugins", Root: "ideHome", Path: "plugins/", Level: aiProtected},
			{ID: "trae.ide.skills", Root: "ideHome", Path: "skills/", Level: aiProtected},
			{ID: "trae.ide.memory", Root: "ideHome", Path: "memory/", Level: aiProtected},
			{ID: "trae.ide.rules", Root: "ideHome", Path: "rules/", Level: aiProtected},
			{ID: "trae.ide.auth", Root: "ideHome", Path: "trae-jwt-token", Level: aiProtected},
			// IDE: the downloaded update (Squirrel keeps it twice).
			{ID: "trae.ide.update", Root: "ideCache", Path: "update.zip", Level: aiSafe},
			{ID: "trae.ide.updatePending", Root: "ideCache", Path: "pending/", Level: aiSafe},
		},
	},
	{
		// Orca (@blade-ai/orca), a terminal coding agent. Its sessions
		// follow Codex's layout: sessions/yyyy/mm/dd/session-*.jsonl.
		ID: "orca", Name: "Orca", Home: orcaHome(),
		// The npm launcher runs as "node …/orca" and starts the native
		// binary …/vendor/<triple>/bin/orca from its package folder.
		Process: []string{"/orca ", "/orca\n", "@blade-ai/orca/"},
		Parts: []aiPart{
			{ID: "orca.sessions", Path: "sessions/", Level: aiSensitive, Sessions: "codex-months", RunSafe: true},
			{ID: "orca.taskSessions", Path: "task-sessions/", Level: aiOptional, Entries: true},
			{ID: "orca.logs", Path: "logs/", Level: aiSafe},
			{ID: "orca.summaryCache", Path: "summary_cache/", Level: aiSafe},
			{ID: "orca.pricingCache", Path: "pricing-cache.json", Level: aiSafe},
			{ID: "orca.config", Path: "config.toml", Level: aiProtected},
			{ID: "orca.folderTrust", Path: "folder_trust.toml", Level: aiProtected},
			{ID: "orca.onboarding", Path: "onboarding.toml", Level: aiProtected},
			{ID: "orca.memory", Path: "memory/", Level: aiProtected},
			{ID: "orca.history", Path: "history.jsonl", Level: aiProtected},
			{ID: "orca.goals", Path: "goals.sqlite3", Level: aiProtected},
			{ID: "orca.sessionsIndex", Path: "sessions-index.sqlite3", Level: aiProtected},
			{ID: "orca.auth", Path: "auth.json", Level: aiProtected},
		},
	},
	{
		// ZCode (zai-org/ZCode): Electron desktop app and CLI sharing ~/.zcode,
		// plus Electron session caches under Application Support / APPDATA.
		ID:        "zcode",
		Name:      "ZCode",
		Home:      ".zcode",
		Worktrees: "zcode",
		Process: []string{
			"/zcode ", "/zcode\n", "zcode-cli", "zcode.cjs", "zcode-lite",
			"ZCode.app/", "ZCode Preview.app/", "/zcode preview.exe",
		},
		Roots: []aiRoot{
			{Key: "desktop", Dirs: zcodeDesktopData},
		},
		Parts: []aiPart{
			// Safe (~/.zcode)
			{ID: "zcode.oldReleases", Path: "lite/releases/", Level: aiSafe, Releases: true, RunSafe: true},
			{ID: "zcode.modelRollout", Path: "cli/rollout/", Level: aiSafe, Entries: true},
			{ID: "zcode.modelDebug", Path: "cli/debug/", Level: aiSafe, Entries: true},
			{ID: "zcode.stdioTraffic", Path: "v2/dev/stdio-traffic/", Level: aiSafe},
			{ID: "zcode.acpProxy", Path: "v2/acp-traffic-proxy/", Level: aiSafe},
			{ID: "zcode.acpDiagnostics", Path: "v2/acp-stream-diagnostics/", Level: aiSafe},
			{ID: "zcode.v2Logs", Path: "v2/logs/", Level: aiSafe, Entries: true},
			{ID: "zcode.cliLogs", Path: "cli/log/", Level: aiSafe, Entries: true},
			{ID: "zcode.logs", Path: "logs/", Level: aiSafe, Entries: true},
			{ID: "zcode.v2Perf", Path: "v2/perf/", Level: aiSafe, Entries: true},
			{ID: "zcode.crashArchive", Path: "v2/crash/archive/", Level: aiSafe, Entries: true},
			{ID: "zcode.cuaLogs", Path: "computer-use/run/*.log", Glob: true, Level: aiSafe},
			{ID: "zcode.exportLogs", Path: "export-log/", Level: aiSafe},
			{ID: "zcode.exportLogStage", Path: "export-log-stage/", Level: aiSafe},
			{ID: "zcode.feedback", Path: "feedback/", Level: aiSafe},
			{ID: "zcode.imageCache", Path: "cli/image-cache/", Level: aiSafe},
			{ID: "zcode.pdfCache", Path: "cli/pdf-cache/", Level: aiSafe},
			{ID: "zcode.editorIcon", Path: "editor-icon/", Level: aiSafe},
			{ID: "zcode.cache", Path: "cache/", Level: aiSafe},
			{ID: "zcode.codingPlanCache", Path: "v2/coding-plan-cache.json", Level: aiSafe},
			{ID: "zcode.botsModelCache", Path: "v2/bots-model-cache.json", Level: aiSafe},
			// Optional (~/.zcode)
			{ID: "zcode.subagentTranscripts", Path: "cli/agents/*/*/transcript.jsonl", Glob: true, Level: aiOptional, RunSafe: true},
			{ID: "zcode.cliExec", Path: "cli/exec/", Level: aiOptional, Entries: true},
			{ID: "zcode.tmp", Path: "tmp/", Level: aiOptional, Entries: true},
			{ID: "zcode.backups", Path: "backup/", Level: aiOptional, Entries: true},
			{ID: "zcode.v2Backups", Path: "v2/backup/", Level: aiOptional, Entries: true},
			{ID: "zcode.v2Migrations", Path: "v2/migrations/", Level: aiOptional, Entries: true},
			{ID: "zcode.cliDbBackups", Path: "cli/db/backup/", Level: aiOptional, Entries: true},
			{ID: "zcode.cliDbBackupsAlt", Path: "cli/db/backups/", Level: aiOptional, Entries: true},
			{ID: "zcode.cliDbBackupFiles", Path: "cli/db/db.sqlite.*", Glob: true, Level: aiOptional},
			{ID: "zcode.v2BackupFiles", Path: "v2/*.bak", Glob: true, Level: aiOptional},
			{ID: "zcode.v2BackupJson", Path: "v2/*.backup.json", Glob: true, Level: aiOptional},
			{ID: "zcode.v2CorruptSettings", Path: "v2/setting.json.corrupt-*", Glob: true, Level: aiOptional},
			{ID: "zcode.v2PreConfig", Path: "v2/config.json.pre-*", Glob: true, Level: aiOptional},
			{ID: "zcode.cliConfigBackups", Path: "cli/config.json.bak*", Glob: true, Level: aiOptional},
			// Protected (~/.zcode)
			{ID: "zcode.cliDb", Path: "cli/db/db.sqlite", Level: aiProtected},
			{ID: "zcode.cliDbWal", Path: "cli/db/db.sqlite-wal", Level: aiProtected},
			{ID: "zcode.cliDbShm", Path: "cli/db/db.sqlite-shm", Level: aiProtected},
			{ID: "zcode.v2Db", Path: "v2/*.sqlite", Glob: true, Level: aiProtected},
			{ID: "zcode.v2DbWal", Path: "v2/*.sqlite-wal", Glob: true, Level: aiProtected},
			{ID: "zcode.v2DbShm", Path: "v2/*.sqlite-shm", Level: aiProtected},
			{ID: "zcode.v2Sessions", Path: "v2/sessions/", Level: aiProtected},
			{ID: "zcode.v2SessionBindings", Path: "v2/session-bindings/", Level: aiProtected},
			{ID: "zcode.v2Checkpoints", Path: "v2/checkpoints/", Level: aiProtected},
			{ID: "zcode.cliArtifacts", Path: "cli/artifacts/", Level: aiProtected},
			{ID: "zcode.gitCheckpoints", Path: "git-checkpoint-index/", Level: aiProtected},
			{ID: "zcode.credentials", Path: "v2/credentials.json", Level: aiProtected},
			{ID: "zcode.settings", Path: "v2/setting.json", Level: aiProtected},
			{ID: "zcode.providerConfig", Path: "v2/provider_config.json", Level: aiProtected},
			{ID: "zcode.cliConfig", Path: "cli/config.json", Level: aiProtected},
			{ID: "zcode.stdioTapConfig", Path: "v2/dev/zcode-stdio-tap.json", Level: aiProtected},
			{ID: "zcode.crashLive", Path: "v2/crash/live/", Level: aiProtected},
			{ID: "zcode.cuaTokens", Path: "computer-use/run/.tokens", Level: aiProtected},
			{ID: "zcode.memory", Path: "AGENTS.md", Level: aiProtected},
			{ID: "zcode.cliMemories", Path: "cli/memories/", Level: aiProtected},
			{ID: "zcode.skills", Path: "skills/", Level: aiProtected},
			{ID: "zcode.cliPlugins", Path: "cli/plugins/", Level: aiProtected},
			{ID: "zcode.cliWorkflows", Path: "cli/workflows/", Level: aiProtected},
			{ID: "zcode.workspace", Path: "workspace/", Level: aiProtected},
			{ID: "zcode.lite", Path: "lite/", Level: aiProtected},
			{ID: "zcode.preinstalledTools", Path: "preinstalled-tools/", Level: aiProtected},
			{ID: "zcode.certs", Path: "v2/certs/", Level: aiProtected},
			{ID: "zcode.security", Path: "security/", Level: aiProtected},
			{ID: "zcode.worktrees", Path: "worktrees/", Level: aiProtected},
			// Desktop Electron (Application Support / APPDATA)
			{ID: "zcode.desktop.cache", Root: "desktop", Path: "session/Cache/", Level: aiSafe},
			{ID: "zcode.desktop.codeCache", Root: "desktop", Path: "session/Code Cache/", Level: aiSafe},
			{ID: "zcode.desktop.gpuCache", Root: "desktop", Path: "session/GPUCache/", Level: aiSafe},
			{ID: "zcode.desktop.dawnGraphite", Root: "desktop", Path: "session/DawnGraphiteCache/", Level: aiSafe},
			{ID: "zcode.desktop.dawnWebGPU", Root: "desktop", Path: "session/DawnWebGPUCache/", Level: aiSafe},
			{ID: "zcode.desktop.webCache", Root: "desktop", Path: "session/Partitions/zcode-embedded-browser/Cache/", Level: aiSafe},
			{ID: "zcode.desktop.webCodeCache", Root: "desktop", Path: "session/Partitions/zcode-embedded-browser/Code Cache/", Level: aiSafe},
			{ID: "zcode.desktop.webGpuCache", Root: "desktop", Path: "session/Partitions/zcode-embedded-browser/GPUCache/", Level: aiSafe},
			{ID: "zcode.desktop.webWorkers", Root: "desktop", Path: "session/Partitions/zcode-embedded-browser/Service Worker/CacheStorage/", Level: aiOptional},
			{ID: "zcode.desktop.webData", Root: "desktop", Path: "session/Partitions/", Level: aiProtected},
			{ID: "zcode.desktop.localStorage", Root: "desktop", Path: "session/Local Storage/", Level: aiProtected},
			{ID: "zcode.desktop.indexedDB", Root: "desktop", Path: "session/IndexedDB/", Level: aiProtected},
			{ID: "zcode.desktop.webStorage", Root: "desktop", Path: "session/WebStorage/", Level: aiProtected},
			{ID: "zcode.desktop.browserPerms", Root: "desktop", Path: "embedded-browser-site-permissions.json", Level: aiProtected},
		},
	},
	{
		ID:        "opencode",
		Name:      "OpenCode",
		Home:      filepath.Join(".local", "share", "opencode"),
		Worktrees: "opencode",
		Process:   []string{"/opencode ", "/opencode\n", "opencode-cli", "OpenCode.app/"}, // slash-ok: process command fragments
		Roots: []aiRoot{
			{Key: "cache", Dirs: opencodeCacheDirs},
			{Key: "state", Dirs: opencodeStateDirs},
			{Key: "config", Dirs: opencodeConfigDirs},
		},
		Parts: []aiPart{
			// ~/.local/share/opencode (data)
			{ID: "opencode.logs", Path: "log/", Level: aiSafe, Entries: true, RunSafe: true},
			{ID: "opencode.toolOutput", Path: "tool-output/", Level: aiSafe, Entries: true, RunSafe: true},
			{ID: "opencode.snapshots", Path: "snapshot/", Level: aiOptional},
			{ID: "opencode.database", Path: "opencode*.db*", Glob: true, Level: aiProtected},
			{ID: "opencode.auth", Path: "auth.json", Level: aiProtected},
			{ID: "opencode.mcpAuth", Path: "mcp-auth.json", Level: aiProtected},
			{ID: "opencode.storage", Path: "storage/", Level: aiProtected},
			{ID: "opencode.repos", Path: "repos/", Level: aiProtected},
			{ID: "opencode.project", Path: "project/", Level: aiProtected},
			// ~/.cache/opencode (cache)
			{ID: "opencode.modelsCache", Root: "cache", Path: "models.json", Level: aiSafe},
			{ID: "opencode.browserExports", Root: "cache", Path: "browser-exports/", Level: aiSafe, Entries: true},
			{ID: "opencode.cachePackages", Root: "cache", Path: "node_modules/", Level: aiOptional},
			{ID: "opencode.bin", Root: "cache", Path: "bin/", Level: aiProtected},
			{ID: "opencode.cacheMeta", Root: "cache", Path: "package.json", Level: aiProtected},
			{ID: "opencode.cacheVersion", Root: "cache", Path: "version", Level: aiProtected},
			// ~/.local/state/opencode (state)
			{ID: "opencode.promptHistory", Root: "state", Path: "prompt-history.jsonl", Level: aiOptional},
			{ID: "opencode.state", Root: "state", Path: "kv.json", Level: aiProtected},
			{ID: "opencode.modelState", Root: "state", Path: "model.json", Level: aiProtected},
			// ~/.config/opencode (config)
			{ID: "opencode.config", Root: "config", Path: "opencode.json*", Glob: true, Level: aiProtected},
			{ID: "opencode.skills", Root: "config", Path: "skills/", Level: aiProtected},
			{ID: "opencode.agents", Root: "config", Path: "agents/", Level: aiProtected},
			{ID: "opencode.commands", Root: "config", Path: "commands/", Level: aiProtected},
			{ID: "opencode.plugins", Root: "config", Path: "plugins/", Level: aiProtected},
			{ID: "opencode.themes", Root: "config", Path: "themes/", Level: aiProtected},
		},
	},
	{
		ID: "agy", Name: "Antigravity CLI", Home: filepath.Join(".gemini", "antigravity-cli"),
		Process: []string{"/agy ", "/agy\n", "antigravity-cli", "/antigravity ", "/antigravity\n"}, // slash-ok: process command fragments
		Parts: []aiPart{
			{ID: "agy.conversations", Path: "brain/", Level: aiSensitive, Sessions: "agy-months", RunSafe: true},
			{ID: "agy.logs", Path: "logs/", Level: aiSafe, Entries: true, RunSafe: true},
			{ID: "agy.log", Path: "log/", Level: aiSafe, Entries: true, RunSafe: true},
			{ID: "agy.cache", Path: "cache/", Level: aiSafe, Entries: true},
			{ID: "agy.mcpCache", Path: "mcp/", Level: aiSafe, Entries: true},
			{ID: "agy.temp", Path: "tmp/", Level: aiSafe, Entries: true},
			{ID: "agy.settings", Path: "settings.json", Level: aiProtected},
			{ID: "agy.adminSettings", Path: "admin_settings.json", Level: aiProtected},
			{ID: "agy.summaries", Path: "conversation_summaries.db*", Glob: true, Level: aiProtected},
			{ID: "agy.builtin", Path: "builtin/", Level: aiProtected},
			{ID: "agy.skills", Path: "skills/", Level: aiProtected},
			{ID: "agy.rules", Path: "rules/", Level: aiProtected},
			{ID: "agy.plugins", Path: "plugins/", Level: aiProtected},
			{ID: "agy.hooks", Path: "hooks/", Level: aiProtected},
			{ID: "agy.mcpConfig", Path: "mcp_config.json", Level: aiProtected},
			{ID: "agy.credentials", Path: "*auth*.json", Glob: true, Level: aiProtected},
		},
	},
}

// orcaHome is Orca's folder in the home folder. Only its macOS layout is
// known, so on Windows it has none and the tool is absent there.
func orcaHome() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	return ".orca"
}

// traeIDEData lists where the TRAE IDE may keep its Electron data, the
// China build first.
func traeIDEData() []string {
	parent := filepath.Join(homeDir(), "Library", "Application Support")
	if runtime.GOOS == "windows" {
		parent = os.Getenv("APPDATA")
	}
	return traeIDENamed(parent)
}

// traeIDECaches lists where the TRAE IDE may keep its downloaded update.
func traeIDECaches() []string {
	if runtime.GOOS == "windows" {
		return nil
	}
	return traeIDENamed(filepath.Join(homeDir(), "Library", "Caches"))
}

// traeIDEHome is the IDE's folder in the home folder (extensions, plugins).
func traeIDEHome() []string { return []string{filepath.Join(homeDir(), ".trae-cn")} }

func traeIDENamed(parent string) []string {
	if parent == "" {
		return nil
	}
	return []string{filepath.Join(parent, "Trae CN"), filepath.Join(parent, "Trae")}
}

// zcodeDesktopData lists where the ZCode desktop app keeps its Electron
// userData, production before Preview.
func zcodeDesktopData() []string {
	parent := filepath.Join(homeDir(), "Library", "Application Support")
	if runtime.GOOS == "windows" {
		parent = os.Getenv("APPDATA")
	}
	if parent == "" {
		return nil
	}
	return []string{filepath.Join(parent, "ZCode"), filepath.Join(parent, "ZCode Preview")}
}

// opencodeXDGDir lists OpenCode's XDG directory when inside the user's home
// folder, followed by the default home-relative location.
func opencodeXDGDir(envVar, sub string, fallback ...string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(dir string) {
		dir = filepath.Clean(dir)
		key := canonical(dir)
		if dir != "" && !seen[key] {
			seen[key] = true
			out = append(out, dir)
		}
	}
	if v := strings.TrimSpace(os.Getenv(envVar)); v != "" && filepath.IsAbs(v) {
		base := homeDir()
		if base != "" && within(canonical(v), canonical(base)) {
			if sub != "" {
				add(filepath.Join(v, sub))
			} else {
				add(v)
			}
		}
	}
	add(filepath.Join(append([]string{homeDir()}, fallback...)...))
	return out
}

func opencodeCacheDirs() []string {
	out := opencodeXDGDir("XDG_CACHE_HOME", "opencode", ".cache", "opencode")
	if runtime.GOOS == "windows" {
		if win := opencodeXDGDir("LOCALAPPDATA", "opencode", ".cache", "opencode"); len(win) > 0 {
			out = append(out, win[0])
		}
	}
	return out
}

func opencodeStateDirs() []string {
	out := opencodeXDGDir("XDG_STATE_HOME", "opencode", ".local", "state", "opencode")
	if runtime.GOOS == "windows" {
		if win := opencodeXDGDir("LOCALAPPDATA", "opencode", ".local", "state", "opencode"); len(win) > 0 {
			out = append(out, win[0])
		}
	}
	return out
}

func opencodeConfigDirs() []string {
	out := opencodeXDGDir("OPENCODE_CONFIG_DIR", "", ".config", "opencode")
	// Also honor XDG_CONFIG_HOME/opencode if OPENCODE_CONFIG_DIR was not set.
	if strings.TrimSpace(os.Getenv("OPENCODE_CONFIG_DIR")) == "" {
		out = opencodeXDGDir("XDG_CONFIG_HOME", "opencode", ".config", "opencode")
	}
	if runtime.GOOS == "windows" {
		if win := opencodeXDGDir("APPDATA", "opencode", ".config", "opencode"); len(win) > 0 {
			out = append(out, win[0])
		}
	}
	return out
}

// aiRootDir is the folder a tool keeps under key ("" for Home), or "" when
// it has none here.
func aiRootDir(tool aiTool, key string) string {
	if key == "" {
		if tool.Home == "" {
			return ""
		}
		root := filepath.Join(homeDir(), tool.Home)
		if info, err := os.Lstat(root); err == nil && info.IsDir() {
			return root
		}
		return ""
	}
	for _, r := range tool.Roots {
		if r.Key != key {
			continue
		}
		for _, d := range r.Dirs() {
			if info, err := os.Lstat(d); err == nil && info.IsDir() {
				return d
			}
		}
	}
	return ""
}

// aiRootKeys are a tool's folder keys, Home ("") first.
func aiRootKeys(tool aiTool) []string {
	keys := []string{""}
	for _, r := range tool.Roots {
		keys = append(keys, r.Key)
	}
	return keys
}

// aiRunKey names an app of a tool in the running map: the tool's id for
// its own, "<id>:<app>" for another.
func aiRunKey(tool aiTool, app string) string {
	if app == "" {
		return tool.ID
	}
	return tool.ID + ":" + app
}

// aiRootRunKey is the running key of the app that uses a folder key.
func aiRootRunKey(tool aiTool, key string) string {
	for _, r := range tool.Roots {
		if r.Key == key {
			return aiRunKey(tool, r.App)
		}
	}
	return tool.ID
}

// aiToolRunning reports whether any app of the tool runs.
func aiToolRunning(running map[string]bool, tool aiTool) bool {
	if running[tool.ID] {
		return true
	}
	return slices.ContainsFunc(tool.Apps, func(a aiApp) bool { return running[aiRunKey(tool, a.Key)] })
}

// AIGroup is a pickable slice of a sensitive part (a project's or a month's
// sessions) or of old releases (one release folder).
type AIGroup struct {
	Key     string `json:"key"`               // project folder or yyyy/mm; release name
	Label   string `json:"label"`             // project path or yyyy-mm; release version
	Size    int64  `json:"size"`              // bytes on disk, recent sessions included
	Count   int    `json:"count"`             // sessions, or 1 for a release
	Last    int64  `json:"last"`              // newest write, unix seconds
	Recent  int    `json:"recent"`            // sessions written in the last 24 hours, left alone
	Gone    bool   `json:"gone"`              // the project folder no longer exists
	Path    string `json:"path"`              // the group's folder, for Show in Finder
	Repo    string `json:"repo,omitempty"`    // worktree rows: the repository's folder
	Branch  string `json:"branch,omitempty"`  // worktree rows: the branch checked out; "" when detached
	State   string `json:"state,omitempty"`   // worktree rows: one of the worktree states
	Changes int    `json:"changes,omitempty"` // worktree rows in state "dirty": uncommitted entries
}

// AIEntry is one of the largest things inside a part, shown when it expands.
type AIEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	IsDir bool   `json:"isDir"`
	Last  int64  `json:"last"`
}

// aiTopN is how many of a part's largest entries the page lists.
const aiTopN = 8

// AIPart is one part of a tool's folder as the page lists it.
type AIPart struct {
	ID      string    `json:"id"`   // known part id, or "unknown:<name>"
	Name    string    `json:"name"` // file or folder name, for unknown parts
	Path    string    `json:"path"` // absolute
	Level   string    `json:"level"`
	Size    int64     `json:"size"`
	Files   int64     `json:"files"`
	Last    int64     `json:"last"`
	Groups  []AIGroup `json:"groups"`  // pickable groups; empty when the part is offered whole
	Top     []AIEntry `json:"top"`     // largest entries inside, for parts without groups
	More    int       `json:"more"`    // entries beyond Top
	Keep    string    `json:"keep"`    // the release kept for old releases
	RunSafe bool      `json:"runSafe"` // can be cleaned while the tool runs
	// Running: the app that uses this part runs (TRAE's IDE or CLI); only
	// run-safe parts are cleaned then.
	Running   bool `json:"running"`
	Worktrees bool `json:"worktrees,omitempty"` // the part lists agent worktrees, one group each
}

// AITool is one tool's folder as the page lists it.
type AITool struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Installed bool   `json:"installed"` // one of its folders exists
	Running   bool   `json:"running"`   // one of its apps runs; see AIPart.Running
	// RunningApps lists the apps that run: "cli" for the tool itself, then
	// its other apps ("ide").
	RunningApps []string `json:"runningApps"`
	Size        int64    `json:"size"`
	Parts       []AIPart `json:"parts"`
}

// AIScanResult is what ScanAITools returns.
type AIScanResult struct {
	Tools     []AITool `json:"tools"`
	ScannedAt int64    `json:"scannedAt"`
}

// aiProcesses lists process commands; tests replace it.
var aiProcesses = func() (string, error) {
	out, err := psCommands()
	return string(out), err
}

// aiRunning reports which tools are running. When processes cannot be
// listed every tool counts as running, so nothing is cleaned blind. A tool's
// other apps (TRAE's IDE) have their own entries, keyed by aiRunKey.
func aiRunning() map[string]bool {
	out, err := aiProcesses()
	windows := runtime.GOOS == "windows"
	running := map[string]bool{}
	for _, tool := range aiTools {
		running[tool.ID] = err != nil || aiCommandRunning(out, tool, windows)
		for _, app := range tool.Apps {
			running[aiRunKey(tool, app.Key)] = err != nil || aiCommandRunning(out, aiTool{Process: app.Process}, windows)
		}
	}
	return running
}

// aiCommandRunning recognizes native CLI binaries and Node launchers on either platform.
func aiCommandRunning(out string, tool aiTool, windows bool) bool {
	patterns := tool.Process
	if windows {
		out = strings.ToLower(strings.ReplaceAll(out, `\`, "/"))
		if tool.ID != "" {
			patterns = append(append([]string(nil), patterns...), "/"+tool.ID+".exe", tool.ID+".exe ") // slash-ok: Windows command lines are normalized to forward slashes
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if windows && tool.ID == "claude" && windowsClaudeDesktop(line, os.Getenv("LOCALAPPDATA")) && !strings.Contains(line, "@anthropic-ai/claude-code/") {
			continue
		}
		if commandLineMatches(line+"\n", patterns) {
			return true
		}
	}
	return false
}

// aiNow is the clock; tests replace it.
var aiNow = time.Now

// ScanAITools measures the folders of the supported AI coding tools.
func (Cleaner) ScanAITools(ctx context.Context) (AIScanResult, error) {
	running := aiRunning()
	res := AIScanResult{ScannedAt: aiNow().Unix()}
	for _, tool := range aiTools {
		t, err := scanAITool(ctx, tool, running, false)
		if err != nil {
			return AIScanResult{}, err
		}
		res.Tools = append(res.Tools, t)
	}
	return res, nil
}

// AIToolInfo is one supported tool as the sidebar lists it.
type AIToolInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Installed bool   `json:"installed"` // its folder exists
}

// ListAITools reports which supported tools have a folder (any of them), without measuring
// anything, so the sidebar can show one entry per installed tool at start.
func (Cleaner) ListAITools() []AIToolInfo {
	out := []AIToolInfo{}
	for _, tool := range aiTools {
		out = append(out, AIToolInfo{ID: tool.ID, Name: tool.Name, Installed: aiToolInstalled(tool)})
	}
	return out
}

// aiToolInstalled reports whether tool keeps a folder here under any of its
// roots.
func aiToolInstalled(tool aiTool) bool {
	return slices.ContainsFunc(aiRootKeys(tool), func(k string) bool { return aiRootDir(tool, k) != "" })
}

// errAIUnknownTool is a tool id the table does not have.
var errAIUnknownTool = errors.New("unknown-tool")

// ScanAITool measures one tool's folder; each tool has its own page, which
// also lists the worktrees the tool's agents made, on macOS.
func (Cleaner) ScanAITool(ctx context.Context, id string) (AIScanResult, error) {
	for _, tool := range aiTools {
		if tool.ID != id {
			continue
		}
		t, err := scanAITool(ctx, tool, aiRunning(), runtime.GOOS == "darwin")
		if err != nil {
			return AIScanResult{}, err
		}
		return AIScanResult{Tools: []AITool{t}, ScannedAt: aiNow().Unix()}, nil
	}
	return AIScanResult{}, errAIUnknownTool
}

// scanAITool measures one tool's folders part by part, and with worktrees
// lists the worktrees its agents made as one more part.
func scanAITool(ctx context.Context, tool aiTool, running map[string]bool, worktrees bool) (AITool, error) {
	home := filepath.Join(homeDir(), tool.Home)
	out := AITool{ID: tool.ID, Name: tool.Name, Path: home, Running: aiToolRunning(running, tool), RunningApps: aiRunningApps(running, tool), Parts: []AIPart{}}
	for _, key := range aiRootKeys(tool) {
		root := aiRootDir(tool, key)
		if root == "" {
			continue
		}
		out.Installed = true
		var found *AIPart
		if key == "" && worktrees && tool.Worktrees != "" {
			found = aiWorktreePart(ctx, tool, running)
		}
		if err := scanAIRoot(ctx, tool, key, root, running[aiRootRunKey(tool, key)], &out, found); err != nil {
			return AITool{}, err
		}
	}
	sort.SliceStable(out.Parts, func(i, j int) bool {
		return aiLevelRank(out.Parts[i].Level) < aiLevelRank(out.Parts[j].Level) ||
			aiLevelRank(out.Parts[i].Level) == aiLevelRank(out.Parts[j].Level) && out.Parts[i].Size > out.Parts[j].Size
	})
	return out, nil
}

// aiRunningApps lists which of a tool's apps run: "cli" for its own, then
// the keys of its other apps.
func aiRunningApps(running map[string]bool, tool aiTool) []string {
	apps := []string{}
	if running[tool.ID] {
		apps = append(apps, "cli")
	}
	for _, a := range tool.Apps {
		if running[aiRunKey(tool, a.Key)] {
			apps = append(apps, a.Key)
		}
	}
	return apps
}

// scanAIRoot measures the parts of one of a tool's folders and adds them to
// out. What the table does not know is listed as unknown, never offered:
// per top-level entry in the tool's own folder (what cli/ holds beside its
// known parts counts as "cli"), as one item in another app's folder (an
// Electron app keeps dozens of its own). worktrees, when not nil, is added
// too, and accounts for the folder it lists.
func scanAIRoot(ctx context.Context, tool aiTool, key, root string, running bool, out *AITool, worktrees *AIPart) error {
	var covered []string // paths a known part accounts for
	for _, part := range tool.Parts {
		if part.Root != key {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		paths := aiPartPaths(root, part)
		if len(paths) == 0 {
			continue
		}
		for _, p := range paths {
			covered = append(covered, filepath.Clean(p))
		}
		// A nested known part (plugins/cache) is measured on its own; its
		// parent (plugins) reports the rest.
		p := AIPart{ID: part.ID, Path: paths[0], Level: part.Level, Groups: []AIGroup{}, RunSafe: part.RunSafe, Running: running}
		if part.Glob {
			p.Path = filepath.Join(root, part.Path)
		}
		for _, path := range paths {
			size, files, last := measureAI(ctx, path, aiNested(tool, part, root))
			p.Size += size
			p.Files += files
			p.Last = max(p.Last, last)
		}
		switch {
		case part.Sessions == "claude-projects":
			p.Groups = claudeProjects(ctx, paths[0])
		case part.Sessions == "codex-months":
			p.Groups = codexMonths(ctx, paths[0])
		case part.Sessions == "trae-projects":
			p.Groups = traeProjects(ctx, paths[0])
		case part.Sessions == "agy-months":
			p.Groups = agyMonths(ctx, paths[0])
		case part.Releases:
			p.Keep, p.Groups = oldReleases(ctx, paths[0])
			// Only the old ones are on offer.
			p.Size, p.Files = 0, int64(len(p.Groups))
			for _, g := range p.Groups {
				p.Size += g.Size
			}
		}
		if p.Size == 0 && p.Files == 0 && len(p.Groups) == 0 {
			continue
		}
		if len(p.Groups) == 0 {
			p.Top, p.More = aiTopEntries(ctx, paths, aiNested(tool, part, root))
		}
		out.Parts = append(out.Parts, p)
	}
	if worktrees != nil {
		out.Parts = slices.DeleteFunc(out.Parts, func(p AIPart) bool { return p.ID == worktrees.ID })
		if worktrees.Path != "" {
			covered = append(covered, worktrees.Path)
		}
		out.Parts = append(out.Parts, *worktrees)
	}
	rest := aiUncovered(root, covered)
	add := func(id, name, path string, paths []string) {
		var size, files, last int64
		for _, p := range paths {
			s, f, l := measureAI(ctx, p, nil)
			size, files, last = size+s, files+f, max(last, l)
		}
		if size == 0 {
			return
		}
		top, more := aiTopEntries(ctx, paths, nil)
		out.Parts = append(out.Parts, AIPart{ID: id, Name: name, Path: path, Level: aiUnknown, Size: size, Files: files, Last: last, Groups: []AIGroup{}, Top: top, More: more, Running: running})
	}
	if key == "" {
		// Grouped by the top-level entry they are in, in folder order.
		var tops []string
		byTop := map[string][]string{}
		for _, p := range rest {
			rel, err := filepath.Rel(root, p)
			if err != nil {
				continue
			}
			top := strings.SplitN(rel, string(filepath.Separator), 2)[0]
			if byTop[top] == nil {
				tops = append(tops, top)
			}
			byTop[top] = append(byTop[top], p)
		}
		for _, top := range tops {
			add("unknown:"+top, top, filepath.Join(root, top), byTop[top])
		}
	} else {
		add("unknown:"+key, filepath.Base(root), root, rest)
	}
	// du counts hard-linked files once.
	if du, err := duSize(ctx, root, 60*time.Second); err == nil {
		out.Size += du
	} else {
		for _, p := range out.Parts {
			if within(p.Path, root) {
				out.Size += p.Size
			}
		}
	}
	return nil
}

// aiWorktreePart lists the worktrees the tool's agents made as one part, a
// group each, largest first; nil when there are none. Claude Code's are in
// the repositories, so the part has no folder of its own and may be cleaned
// while it runs, worktree by worktree; Codex's are in ~/.codex/worktrees.
func aiWorktreePart(ctx context.Context, tool aiTool, running map[string]bool) *AIPart {
	found := findWorktrees(ctx, tool.Worktrees)
	if len(found) == 0 {
		return nil
	}
	p := AIPart{ID: tool.ID + ".worktrees", Level: aiSensitive, Groups: []AIGroup{}, Worktrees: true, RunSafe: tool.Worktrees == "claude", Running: running[tool.ID]}
	switch tool.Worktrees {
	case "codex", "zcode":
		p.Path = filepath.Join(homeDir(), tool.Home, "worktrees")
	case "opencode":
		p.Path = filepath.Join(homeDir(), tool.Home, "worktree")
	}
	for _, w := range found {
		p.Size += w.Size
		p.Files++
		p.Last = max(p.Last, w.Last)
		p.Groups = append(p.Groups, AIGroup{Key: w.Path, Label: w.Name, Size: w.Size, Count: 1, Last: w.Last, Path: w.Path, Repo: w.Repo, Branch: w.Branch, State: w.State, Changes: w.Changes})
	}
	sort.SliceStable(p.Groups, func(i, j int) bool { return p.Groups[i].Size > p.Groups[j].Size })
	return &p
}

// aiUncovered lists the entries in dir that no covered path is or holds,
// going into the folders that hold one. Finder's .DS_Store files are left out.
func aiUncovered(dir string, covered []string) []string {
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if e.Name() == ".DS_Store" || slices.ContainsFunc(covered, func(c string) bool { return within(p, c) }) {
			continue
		}
		if e.IsDir() && slices.ContainsFunc(covered, func(c string) bool { return within(c, p) }) {
			out = append(out, aiUncovered(p, covered)...)
			continue
		}
		out = append(out, p)
	}
	return out
}

// aiLevelRank orders parts on the page: what can be cleaned first.
func aiLevelRank(level string) int {
	return slices.Index([]string{aiSafe, aiOptional, aiSensitive, aiUnknown, aiProtected}, level)
}

// aiPartPaths returns the existing paths a part matches, in order.
func aiPartPaths(root string, part aiPart) []string {
	if part.Glob {
		matches, _ := filepath.Glob(filepath.Join(root, part.Path))
		sort.Strings(matches)
		return matches
	}
	path := filepath.Join(root, strings.TrimSuffix(part.Path, "/"))
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&fs.ModeSymlink != 0 {
		return nil
	}
	if strings.HasSuffix(part.Path, "/") != info.IsDir() {
		return nil
	}
	return []string{path}
}

// aiNested returns the folders of other known parts inside part's folder,
// which part's size leaves out. Of a nested releases folder only the old
// releases are left out: the release in use counts in part.
func aiNested(tool aiTool, part aiPart, root string) []string {
	if part.Glob {
		return nil
	}
	base := filepath.Clean(filepath.Join(root, part.Path))
	var nested []string
	for _, other := range tool.Parts {
		if other.ID == part.ID || other.Glob || other.Root != part.Root {
			continue
		}
		p := filepath.Clean(filepath.Join(root, other.Path))
		if p == base || !within(p, base) {
			continue
		}
		if other.Releases {
			_, old := releaseFolders(p)
			nested = append(nested, old...)
			continue
		}
		nested = append(nested, p)
	}
	return nested
}

// measureAI sums a path's size on disk without following links, skipping
// the folders in skip. A file with several hard links inside path counts
// once (TRAE's CLI links its 260 MB binary under four names).
func measureAI(ctx context.Context, path string, skip []string) (size, files, last int64) {
	seen := map[uint64]bool{}
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil
		}
		if d.IsDir() && slices.Contains(skip, filepath.Clean(p)) {
			return filepath.SkipDir
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		files++
		last = max(last, info.ModTime().Unix())
		if id, linked := hardLinkID(info); linked {
			if seen[id] {
				return nil
			}
			seen[id] = true
		}
		size += onDisk(info)
		return nil
	})
	return size, files, last
}

// claudeProjects groups Claude Code's transcripts by project folder.
func claudeProjects(ctx context.Context, dir string) []AIGroup {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []AIGroup{}
	}
	cutoff := aiNow().Add(-aiRecent).Unix()
	groups := []AIGroup{}
	for _, e := range entries {
		if !e.IsDir() || ctx.Err() != nil {
			continue
		}
		path := filepath.Join(dir, e.Name())
		g := AIGroup{Key: e.Name(), Label: e.Name(), Path: path}
		var cwd string
		_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			g.Size += onDisk(info)
			g.Last = max(g.Last, info.ModTime().Unix())
			// Top-level transcripts are sessions; subagent logs belong to one.
			if filepath.Dir(p) == path && strings.HasSuffix(p, ".jsonl") {
				g.Count++
				if info.ModTime().Unix() > cutoff {
					g.Recent++
				}
				if cwd == "" {
					cwd = jsonlField(p, "cwd")
				}
			}
			return nil
		})
		if cwd != "" {
			g.Label = cwd
			g.Gone = !fileExists(cwd)
		}
		if g.Size > 0 {
			groups = append(groups, g)
		}
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Size > groups[j].Size })
	return groups
}

// codexMonths groups Codex's rollouts by month: sessions/yyyy/mm/dd/*.jsonl.
func codexMonths(ctx context.Context, dir string) []AIGroup {
	cutoff := aiNow().Add(-aiRecent).Unix()
	byMonth := map[string]*AIGroup{}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		parts := strings.Split(strings.TrimPrefix(p, dir+string(filepath.Separator)), string(filepath.Separator))
		if len(parts) < 2 || len(parts[0]) != 4 || len(parts[1]) != 2 {
			return nil
		}
		key := parts[0] + "/" + parts[1] // slash-ok: Codex month keys use yyyy/mm independent of filesystem separators
		g := byMonth[key]
		if g == nil {
			g = &AIGroup{Key: key, Label: parts[0] + "-" + parts[1], Path: filepath.Join(dir, parts[0], parts[1])}
			byMonth[key] = g
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		g.Size += onDisk(info)
		g.Last = max(g.Last, info.ModTime().Unix())
		if strings.HasSuffix(p, ".jsonl") {
			g.Count++
			if info.ModTime().Unix() > cutoff {
				g.Recent++
			}
		}
		return nil
	})
	groups := []AIGroup{}
	for _, g := range byMonth {
		groups = append(groups, *g)
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Key > groups[j].Key })
	return groups
}

// agyConvStats measures one conversation directory under ~/.gemini/antigravity-cli/brain/
// and computes its yyyy/mm month key and label from its newest modification time.
func agyConvStats(ctx context.Context, convDir string, dirMod time.Time) (key, label string, size, last int64) {
	size, _, last = measureAI(ctx, convDir, nil)
	if size == 0 {
		return "", "", 0, 0
	}
	if last == 0 {
		last = dirMod.Unix()
	}
	ts := time.Unix(last, 0).In(time.Local)
	return ts.Format("2006/01"), ts.Format("2006-01"), size, last
}

// agyMonths groups Antigravity CLI conversation directories under brain/ by month.
func agyMonths(ctx context.Context, dir string) []AIGroup {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []AIGroup{}
	}
	cutoff := aiNow().Add(-aiRecent)
	byMonth := map[string]*AIGroup{}
	for _, e := range entries {
		if ctx.Err() != nil {
			break
		}
		if !e.IsDir() || e.Type()&fs.ModeSymlink != 0 {
			continue
		}
		convDir := filepath.Join(dir, e.Name())
		info, err := e.Info()
		if err != nil {
			continue
		}
		key, label, size, last := agyConvStats(ctx, convDir, info.ModTime())
		if size == 0 {
			continue
		}
		g := byMonth[key]
		if g == nil {
			g = &AIGroup{Key: key, Label: label, Path: dir}
			byMonth[key] = g
		}
		g.Size += size
		g.Count++
		g.Last = max(g.Last, last)
		if aiDirRecent(convDir, cutoff) {
			g.Recent++
		}
	}
	groups := []AIGroup{}
	for _, g := range byMonth {
		groups = append(groups, *g)
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Key > groups[j].Key })
	return groups
}

// traeProjects groups TRAE CLI sessions by project, the cwd their
// session_meta names: cli/sessions/yyyy/mm/dd/rollout-*.jsonl. A project's
// sessions are spread over the date folders, so the whole tree is walked.
// A session's companions (rollout-*.jsonl.lock, rollout-*.artifacts/) count
// with it.
func traeProjects(ctx context.Context, dir string) []AIGroup {
	cutoff := aiNow().Add(-aiRecent).Unix()
	byCwd := map[string]*AIGroup{}
	cwds := map[string]string{} // session file → cwd, read once
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		session := traeSessionOf(p)
		if session == "" {
			return nil
		}
		cwd, ok := cwds[session]
		if !ok {
			cwd = jsonlField(session, "cwd")
			cwds[session] = cwd
		}
		g := byCwd[cwd]
		if g == nil {
			g = &AIGroup{Key: cwd, Label: cwd, Path: cwd}
			byCwd[cwd] = g
		}
		g.Size += onDisk(info)
		g.Last = max(g.Last, info.ModTime().Unix())
		if p == session {
			g.Count++
			if info.ModTime().Unix() > cutoff {
				g.Recent++
			}
		}
		return nil
	})
	groups := []AIGroup{}
	for cwd, g := range byCwd {
		// Without a cwd there is no key to pick the sessions by.
		if cwd == "" || g.Size == 0 {
			continue
		}
		g.Gone = !fileExists(cwd)
		groups = append(groups, *g)
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Size > groups[j].Size })
	return groups
}

// traeSessionOf is the session file a path under TRAE's sessions folder
// belongs to: itself, its .lock, or its .artifacts folder; "" for others.
func traeSessionOf(p string) string {
	switch {
	case strings.HasSuffix(p, ".jsonl"):
		return p
	case strings.HasSuffix(p, ".jsonl.lock"):
		return strings.TrimSuffix(p, ".lock")
	}
	marker := ".artifacts" + string(filepath.Separator)
	if i := strings.Index(p, marker); i > 0 {
		return p[:i] + ".jsonl"
	}
	return ""
}

// oldReleases lists the release folders a "current" link next to dir does
// not point to. Without a readable link nothing is offered: the version in
// use cannot be told apart.
func oldReleases(ctx context.Context, dir string) (keep string, groups []AIGroup) {
	groups = []AIGroup{}
	keep, old := releaseFolders(dir)
	for _, p := range old {
		if ctx.Err() != nil {
			break
		}
		name := filepath.Base(p)
		size, _, last := measureAI(ctx, p, nil)
		groups = append(groups, AIGroup{Key: name, Label: strings.SplitN(name, "-", 2)[0], Size: size, Count: 1, Last: last, Path: p})
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Key < groups[j].Key })
	return keep, groups
}

// releaseFolders returns the release a "current" link next to dir points to
// and the other release folders in dir, without measuring them. Without a
// readable link it returns none.
func releaseFolders(dir string) (keep string, old []string) {
	target, err := os.Readlink(filepath.Join(filepath.Dir(dir), "current"))
	if err != nil {
		return "", nil
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(dir), target)
	}
	keep = filepath.Base(filepath.Clean(target))
	if filepath.Dir(filepath.Clean(target)) != filepath.Clean(dir) || !fileExists(target) {
		return "", nil
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() && e.Name() != keep {
			old = append(old, filepath.Join(dir, e.Name()))
		}
	}
	return keep, old
}

// aiTopEntries lists the largest direct entries of a part: a folder's
// children, or the files a glob matched. Folders in skip (nested known parts)
// are left out. It returns the top aiTopN and how many more there are.
func aiTopEntries(ctx context.Context, paths []string, skip []string) ([]AIEntry, int) {
	var all []AIEntry
	add := func(path string, d fs.DirEntry) {
		if slices.Contains(skip, filepath.Clean(path)) || d.Type()&fs.ModeSymlink != 0 {
			return
		}
		size, _, last := measureAI(ctx, path, skip)
		if size == 0 {
			return
		}
		all = append(all, AIEntry{Name: d.Name(), Path: path, Size: size, IsDir: d.IsDir(), Last: last})
	}
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			add(path, fs.FileInfoToDirEntry(info))
			continue
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				break
			}
			add(filepath.Join(path, e.Name()), e)
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Size > all[j].Size })
	if len(all) <= aiTopN {
		if all == nil {
			all = []AIEntry{}
		}
		return all, 0
	}
	return all[:aiTopN], len(all) - aiTopN
}

// jsonlField reads a string field from the first lines of a JSON Lines file.
func jsonlField(path, field string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for i := 0; i < 20 && sc.Scan(); i++ {
		var line map[string]any
		if json.Unmarshal(sc.Bytes(), &line) != nil {
			continue
		}
		if v, ok := line[field].(string); ok && v != "" {
			return v
		}
		if payload, ok := line["payload"].(map[string]any); ok {
			if v, ok := payload[field].(string); ok && v != "" {
				return v
			}
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Cleaning
// ---------------------------------------------------------------------------

// AISelection picks a part, or some of its groups.
type AISelection struct {
	Tool   string   `json:"tool"`
	Part   string   `json:"part"`
	Groups []string `json:"groups"`         // group keys; required for parts with groups
	Seen   []string `json:"seen,omitempty"` // worktree parts: each group's State as the user saw it, in the order of Groups
}

// AIPartResult reports one selection's outcome.
type AIPartResult struct {
	Tool    string   `json:"tool"`
	Part    string   `json:"part"`
	Moved   int64    `json:"moved"`   // paths moved to the Trash
	Freed   int64    `json:"freed"`   // bytes
	Kept    int64    `json:"kept"`    // sessions or file items left alone
	Skipped string   `json:"skipped"` // unknown, running, blocked, in-use; models also cancelled, missing, changed; "" when cleaned
	Failed  []string `json:"failed"`
}

// AICleanResult is what CleanAITools returns.
type AICleanResult struct {
	Parts []AIPartResult `json:"parts"`
	Freed int64          `json:"freed"`
}

// CleanAITools moves the selected parts to the Trash. While a tool runs only
// its run-safe parts (old releases, sessions, leftovers) are cleaned; files
// it has open are still left alone. Protected and unknown parts are refused;
// sessions written in the last 24 hours are kept.
func (Cleaner) CleanAITools(ctx context.Context, selections []AISelection) (AICleanResult, error) {
	running := aiRunning()
	guard := probeUsage()
	res := AICleanResult{Parts: []AIPartResult{}}
	for _, sel := range selections {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		r := cleanAIPart(sel, running, guard, ctx)
		res.Freed += r.Freed
		res.Parts = append(res.Parts, r)
	}
	return res, nil
}

// errAIRefused is a selection the safety rules turn down.
var errAIRefused = errors.New("blocked")

// cleanAIPart cleans one selection.
func cleanAIPart(sel AISelection, running map[string]bool, guard *usageGuard, contexts ...context.Context) AIPartResult {
	ctx := context.Background()
	if len(contexts) > 0 && contexts[0] != nil {
		ctx = contexts[0]
	}
	if tool, ok := aiWorktreeTool(sel); ok {
		return cleanAIWorktrees(ctx, sel, tool, running, guard)
	}
	r := AIPartResult{Tool: sel.Tool, Part: sel.Part, Failed: []string{}}
	tool, part, ok := findAIPart(sel.Tool, sel.Part)
	switch {
	case !ok:
		r.Skipped = "unknown"
		return r
	case running[aiRootRunKey(tool, part.Root)] && !part.RunSafe:
		r.Skipped = "running"
		return r
	case part.Level == aiProtected || part.Level == aiUnknown:
		r.Skipped = "blocked"
		return r
	}
	root := aiRootDir(tool, part.Root)
	if root == "" {
		return r
	}
	targets, kept, err := aiTargets(root, tool, part, sel.Groups)
	r.Kept = kept
	if err != nil {
		r.Skipped = "blocked"
		return r
	}
	for _, target := range targets {
		if !aiRemovable(root, tool, target) {
			r.Failed = append(r.Failed, displayHome(target)+": blocked")
			continue
		}
		if guard.inUse(resolvePath(target)) {
			r.Kept++
			continue
		}
		size, _, _ := measureAI(context.Background(), target, nil)
		if err := trashWithContext(ctx, target); err != nil {
			r.Failed = append(r.Failed, displayHome(target)+": "+err.Error())
			continue
		}
		r.Moved++
		r.Freed += size
	}
	if r.Moved == 0 && len(r.Failed) == 0 && r.Kept > 0 {
		r.Skipped = "in-use"
	}
	return r
}

// aiWorktreeTool is the tool whose worktrees sel picks from: its part is
// <tool>.worktrees.
func aiWorktreeTool(sel AISelection) (aiTool, bool) {
	for _, tool := range aiTools {
		if tool.ID == sel.Tool && tool.Worktrees != "" && sel.Part == tool.ID+".worktrees" {
			return tool, true
		}
	}
	return aiTool{}, false
}

// cleanAIWorktrees moves the selected worktrees of tool's agents to the
// Trash, each while it is still in the state the user saw. A worktree is
// named by its path, which must be one a listing finds now: what the page
// sends is not taken on its word. Only the selected ones are judged again.
// Off macOS nothing is looked at.
func cleanAIWorktrees(ctx context.Context, sel AISelection, tool aiTool, running map[string]bool, guard *usageGuard) AIPartResult {
	r := AIPartResult{Tool: sel.Tool, Part: sel.Part, Failed: []string{}}
	switch {
	case runtime.GOOS != "darwin":
		r.Skipped = "blocked"
		return r
	case running[tool.ID] && tool.Worktrees != "claude":
		r.Skipped = "running"
		return r
	case len(sel.Groups) == 0 || len(sel.Seen) != len(sel.Groups):
		r.Skipped = "blocked"
		return r
	}
	paths := worktreePaths(ctx, tool.Worktrees, worktreeUse().Sessions)
	for i, key := range sel.Groups {
		if ctx.Err() != nil {
			break
		}
		if !slices.Contains(paths, key) {
			r.Failed = append(r.Failed, displayHome(key)+": "+wtFailChanged)
			continue
		}
		freed, code := removeWorktree(ctx, agentWorktree{Path: key}, sel.Seen[i], guard)
		switch code {
		case "":
			r.Moved++
			r.Freed += freed
		case "in-use":
			r.Kept++
		case wtCancelled:
			// Nothing changed, and the clean stops before the next one.
		default:
			r.Failed = append(r.Failed, displayHome(key)+": "+code)
		}
	}
	if r.Moved == 0 && len(r.Failed) == 0 && r.Kept > 0 {
		r.Skipped = "in-use"
	}
	return r
}

// findAIPart looks a selection up in the table.
func findAIPart(toolID, partID string) (aiTool, aiPart, bool) {
	for _, tool := range aiTools {
		if tool.ID != toolID {
			continue
		}
		for _, part := range tool.Parts {
			if part.ID == partID {
				return tool, part, true
			}
		}
	}
	return aiTool{}, aiPart{}, false
}

// aiTargets turns a selection into the paths to move to the Trash, and
// counts the recent sessions it leaves alone.
func aiTargets(root string, tool aiTool, part aiPart, groups []string) (targets []string, kept int64, err error) {
	paths := aiPartPaths(root, part)
	if len(paths) == 0 {
		return nil, 0, nil
	}
	cutoff := aiNow().Add(-aiRecent)
	switch {
	case part.ID == "trae.ide.chats":
		// The encrypted database cannot be split into conversations. Keep
		// its entire family when any member (including WAL/SHM) is recent
		// or cannot be safely statted as a regular file.
		for _, path := range paths {
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
				// Count retained file items, not conversations in the database.
				return nil, int64(len(paths)), nil
			}
		}
		return paths, 0, nil
	case part.ID == "zcode.subagentTranscripts":
		// Skip the entire parent session folder (cli/agents/<sess>) whenever
		// any file inside it was written within the last 24 hours, so active
		// subagents and sibling metadata are never stripped mid-run.
		sessionRecent := map[string]bool{}
		for _, path := range paths {
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() {
				kept++
				continue
			}
			sessDir := filepath.Dir(filepath.Dir(path))
			recent, ok := sessionRecent[sessDir]
			if !ok {
				recent = aiDirRecent(sessDir, cutoff)
				sessionRecent[sessDir] = recent
			}
			if recent {
				kept++
				continue
			}
			targets = append(targets, path)
		}
		return targets, kept, nil
	case part.Sessions == "trae-projects":
		// Keys are project folders (absolute). A session goes with its
		// .lock and .artifacts folder, only when none of them is recent.
		if len(groups) == 0 {
			return nil, 0, errAIRefused
		}
		want := map[string]bool{}
		for _, key := range groups {
			if !filepath.IsAbs(key) || filepath.Clean(key) != key {
				return nil, 0, errAIRefused
			}
			want[key] = true
		}
		dir := paths[0]
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() || !strings.HasSuffix(p, ".jsonl") || !want[jsonlField(p, "cwd")] {
				return nil
			}
			session := []string{p}
			for _, c := range []string{p + ".lock", strings.TrimSuffix(p, ".jsonl") + ".artifacts"} {
				if _, err := os.Lstat(c); err == nil {
					session = append(session, c)
				}
			}
			for _, c := range session {
				if _, _, last := measureAI(context.Background(), c, nil); time.Unix(last, 0).After(cutoff) {
					kept++
					return nil
				}
			}
			targets = append(targets, session...)
			return nil
		})
		return targets, kept, nil
	case part.Sessions == "agy-months":
		if len(groups) == 0 {
			return nil, 0, errAIRefused
		}
		want := map[string]bool{}
		for _, key := range groups {
			clean := filepath.ToSlash(filepath.Clean(key))
			if clean == "." || len(clean) != 7 || clean[4] != '/' || filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") || strings.Contains(clean, "/../") {
				return nil, 0, errAIRefused
			}
			want[clean] = true
		}
		dir := paths[0]
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, 0, nil
		}
		for _, e := range entries {
			if !e.IsDir() || e.Type()&fs.ModeSymlink != 0 {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			convDir := filepath.Join(dir, e.Name())
			key, _, size, _ := agyConvStats(context.Background(), convDir, info.ModTime())
			if size == 0 || !want[key] {
				continue
			}
			if aiDirRecent(convDir, cutoff) {
				kept++
				continue
			}
			targets = append(targets, convDir)
		}
		return targets, kept, nil
	case part.Sessions != "" || part.Releases:
		if len(groups) == 0 {
			return nil, 0, errAIRefused
		}
		dir := paths[0]
		keep := ""
		if part.Releases {
			keep, _ = releaseFolders(dir)
			if keep == "" {
				return nil, 0, errAIRefused
			}
		}
		for _, key := range groups {
			// A key names a folder inside dir: no escaping it. Keys use "/" on
			// every platform (a month is yyyy/mm), so the checks below read the
			// slash form; Clean alone turns it into "\" on Windows.
			clean := filepath.ToSlash(filepath.Clean(key))
			if clean == "." || clean == keep || filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") || strings.Contains(clean, "/../") {
				return nil, 0, errAIRefused
			}
			if part.Sessions == "codex-months" && (len(clean) != 7 || clean[4] != '/') {
				return nil, 0, errAIRefused
			}
			if part.Sessions != "codex-months" && strings.Contains(clean, "/") {
				return nil, 0, errAIRefused
			}
			group := filepath.Join(dir, clean)
			if part.Releases {
				targets = append(targets, group)
				continue
			}
			// Sessions: move the files one by one, keeping recent ones.
			_ = filepath.WalkDir(group, func(p string, d fs.DirEntry, err error) error {
				if err != nil || !d.Type().IsRegular() {
					return nil
				}
				info, err := d.Info()
				if err != nil {
					return nil
				}
				if info.ModTime().After(cutoff) {
					if strings.HasSuffix(p, ".jsonl") && (part.Sessions == "codex-months" || filepath.Dir(p) == group) {
						kept++
					}
					return nil
				}
				targets = append(targets, p)
				return nil
			})
			// A Claude session's folder (subagents, tool results) goes with it.
			if part.Sessions == "claude-projects" {
				targets = claudeSessionFolders(group, targets, cutoff)
			}
		}
		return targets, kept, nil
	case part.Entries:
		// Entry by entry: the in-use guard keeps the ones open now.
		for _, dir := range paths {
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				targets = append(targets, filepath.Join(dir, e.Name()))
			}
		}
		return targets, 0, nil
	default:
		return paths, 0, nil
	}
}

// aiDirRecent reports whether any entry inside dir was modified at or after
// cutoff, failing closed if the directory or any entry cannot be inspected.
func aiDirRecent(dir string, cutoff time.Time) bool {
	recent := false
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			recent = true
			return fs.SkipAll
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			recent = true
			return fs.SkipAll
		}
		info, err := d.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			recent = true
			return fs.SkipAll
		}
		return nil
	})
	return recent || err != nil
}

// claudeSessionFolders replaces the files of a Claude session's folder
// (<id>/subagents/...) with the folder itself when its transcript <id>.jsonl
// is being moved too and nothing in it is recent.
func claudeSessionFolders(group string, targets []string, cutoff time.Time) []string {
	moving := map[string]bool{}
	for _, t := range targets {
		moving[t] = true
	}
	var out []string
	folders := map[string]bool{}
	for _, t := range targets {
		rel := strings.TrimPrefix(t, group+string(filepath.Separator))
		first, rest, nested := strings.Cut(rel, string(filepath.Separator))
		if !nested || rest == "" {
			out = append(out, t)
			continue
		}
		folder := filepath.Join(group, first)
		if !moving[folder+".jsonl"] {
			// An orphaned folder: leave it to its transcript.
			continue
		}
		if !folders[folder] {
			folders[folder] = true
			_, _, last := measureAI(context.Background(), folder, nil)
			if time.Unix(last, 0).Before(cutoff) {
				out = append(out, folder)
			}
		}
	}
	return out
}

// aiRemovable checks a target against the tool's folder and protected parts
// right before it moves.
func aiRemovable(root string, tool aiTool, target string) bool {
	real := resolvePath(target)
	realRoot := resolvePath(root)
	if (real == realRoot || !within(real, realRoot)) || !safeToClean(target) || !platformRemovalSafe(target) {
		return false
	}
	info, err := os.Lstat(target)
	if err != nil || info.Mode()&fs.ModeSymlink != 0 {
		return false
	}
	for _, part := range tool.Parts {
		if part.Level != aiProtected {
			continue
		}
		dir := aiRootDir(tool, part.Root)
		if dir == "" {
			continue
		}
		for _, p := range aiPartPaths(dir, part) {
			rp := resolvePath(p)
			// The target is a protected part, or holds one. Being inside a
			// protected folder is fine when a known cleanable part lives there
			// (plugins/cache inside plugins).
			if within(rp, real) {
				return false
			}
			if real != rp && within(real, rp) && !aiInsideCleanable(tool, real) {
				return false
			}
		}
	}
	return true
}

// aiInsideCleanable reports whether path is inside a cleanable part's folder.
func aiInsideCleanable(tool aiTool, path string) bool {
	for _, part := range tool.Parts {
		if part.Level == aiProtected || part.Level == aiUnknown || part.Glob {
			continue
		}
		dir := aiRootDir(tool, part.Root)
		if dir == "" {
			continue
		}
		if within(path, resolvePath(filepath.Join(dir, part.Path))) {
			return true
		}
	}
	return false
}

// displayHome shortens the home folder to ~ in messages.
func displayHome(p string) string {
	if p == homeDir() {
		return p
	}
	return shortHome(p)
}

// windowsClaudeDesktop recognizes the versioned Squirrel install, leaving unknown Claude binaries conservative.
func windowsClaudeDesktop(command, localAppData string) bool {
	root := strings.ToLower(strings.ReplaceAll(localAppData, `\`, "/"))
	if !windowsLocalPath(root) {
		return false
	}
	exe, after, ok := strings.Cut(command, ".exe")
	if !ok || after != "" && !strings.ContainsAny(after[:1], " \"\t\r\n") {
		return false
	}
	exe = strings.TrimPrefix(strings.TrimSpace(exe), `"`)
	prefix := strings.TrimRight(root, "/") + "/anthropicclaude/app-"
	if !strings.HasPrefix(exe, prefix) {
		return false
	}
	version, name, found := strings.Cut(strings.TrimPrefix(exe, prefix), "/")
	if !found || name != "claude" {
		return false
	}
	parts := strings.Split(version, ".")
	if len(parts) < 3 || len(parts) > 4 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		for _, digit := range part {
			if digit < '0' || digit > '9' {
				return false
			}
		}
	}
	return true
}
