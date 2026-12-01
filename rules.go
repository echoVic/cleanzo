package main

import (
	"runtime"
	"slices"
	"time"
)

// junkGroup names a junk page group.
type junkGroup string

// Junk groups separate caches from items requiring review.
const (
	groupSystem   junkGroup = "system"
	groupApps     junkGroup = "apps"
	groupBrowsers junkGroup = "browsers"
	groupUpdates  junkGroup = "updates"
	groupDev      junkGroup = "dev"
	groupProjects junkGroup = "projects"
	groupReview   junkGroup = "review"
	groupCustom   junkGroup = "custom"
)

// targetMode chooses directory contents or matched paths.
type targetMode int

// Target modes describe what a rule removes.
const (
	entriesOf targetMode = iota
	matched
	recursiveFiles // matching files and installer bundles; never ordinary folders
)

// Target locates a rule's entries, optionally filtering their names.
type Target struct {
	Pattern string
	Mode    targetMode
	Names   []string
}

// detailKind chooses separately selectable item metadata.
type detailKind int

// Detail kinds describe the item's sub-items.
const (
	detailNone detailKind = iota
	detailFiles
	detailBackups
	detailArchives
	detailDeviceSupport
	detailInstallers
	detailCrashpad
)

// Rule describes a known junk location and how to clean it.
type Rule struct {
	ID             string
	Group          junkGroup
	Targets        []Target
	Owners         []string
	Default, Trash bool
	MinAge         time.Duration
	Detail         detailKind
	Command        *toolCommand
	ExcludeNames   []string // case-insensitive filename patterns never offered by this rule
	Reserve        []string // folders the rule cleans only in part; no other item takes the rest
	// Keep names the entries of the rule's folders that are never offered. ok
	// false means they cannot be told apart from the rest, and the rule then
	// offers nothing.
	Keep func(env junkEnv) (names []string, ok bool)
	// Contents empties the report queues inside each matched Crashpad folder
	// and keeps the folders and settings.dat: the app's crash handler keeps
	// running and writing there.
	Contents bool
	// RecycleBin uses the native volume bin instead of filesystem candidates.
	RecycleBin bool
}

// recoveryKind says what brings back what a row removes.
type recoveryKind string

// Recovery kinds, from what costs nothing to what stays gone.
const (
	recoverRebuild  recoveryKind = "rebuild"  // made again on this computer as the app or tool runs
	recoverDownload recoveryKind = "download" // fetched again when it is needed, which takes a network
	recoverLeftover recoveryKind = "leftover" // nothing uses it again
	recoverGone     recoveryKind = "gone"     // stays gone until the user gets it again
)

// Rows that are no catalog rule: an app re-downloads or regenerates its
// caches, a project installs its dependencies again, and nothing is known of
// what a custom folder holds.
const (
	appCacheRecovery = recoverDownload
	projectRecovery  = recoverDownload
	customRecovery   = recoverGone
)

// ruleRecovery groups the rules of both catalogs by what brings their
// contents back. Where a rule's contents differ, it takes the kind that
// costs the user more.
var ruleRecovery = map[recoveryKind][]string{
	recoverRebuild: {
		"sys.apple", "sys.shadercache",
		"dev.go-build", "dev.xcode", "dev.simulator-caches", "dev.android",
		"dev.docker-cache", "dev.podman-cache",
		// Xcode copies a device's support files again the next time it connects.
		"review.device-support",
	},
	recoverDownload: {
		"browser.chrome", "browser.chromium", "browser.edge", "browser.brave", "browser.arc", "browser.dia",
		"browser.safari", "browser.firefox", "browser.opera", "browser.vivaldi", "browser.qq",
		"app.lark", "app.doubao-work", "app.doubao", "app.aime",
		// An app downloads its update again while it still wants it.
		"update.shipit", "update.sparkle", "update.updaters",
		"dev.npm", "dev.npx", "dev.pnpm", "dev.pnpm-store", "dev.pnpm-store-home", "dev.yarn", "dev.bun",
		"dev.corepack", "dev.node-gyp", "dev.electron", "dev.typescript", "dev.puppeteer", "dev.playwright",
		"dev.pip", "dev.uv", "dev.poetry", "dev.conda", "dev.cargo", "dev.go-mod",
		"dev.cocoapods", "dev.swiftpm", "dev.carthage", "dev.gradle", "dev.maven", "dev.homebrew", "dev.nuget", "dev.scoop", "dev.winget",
		// Finder downloads the firmware again when a device is restored; Xcode fetches runtimes again.
		"review.ipsw", "review.simulator-runtimes",
	},
	recoverLeftover: {
		"sys.crashdumps", "sys.wer", "sys.logs", "sys.temp",
		"dev.homebrew-old",
		// A simulator whose runtime is gone cannot start; dangling images are untagged build intermediates.
		"review.simulators", "review.docker-images", "review.podman-images",
	},
	recoverGone: {
		"sys.trash",
		"review.ios-backups", "review.xcode-archives", "review.mail-downloads",
		// The user downloads or installs these again by hand.
		"review.installers", "review.partial-downloads", "review.node-versions", "review.rust-toolchains", "review.android-avd",
	},
}

// ruleRecoveryByID is ruleRecovery by rule.
var ruleRecoveryByID = func() map[string]recoveryKind {
	byID := map[string]recoveryKind{}
	for kind, ids := range ruleRecovery {
		for _, id := range ids {
			byID[id] = kind
		}
	}
	return byID
}()

// recoveryOf is the recovery kind of a catalog rule, empty for an ID that is
// none.
func recoveryOf(id string) recoveryKind { return ruleRecoveryByID[id] }

// darwinJunkRules is the macOS rule table, in claim order: a path matched by an earlier
// rule is left out of every later rule and of the generic app caches.
var darwinJunkRules = []Rule{
	// review: user data or costly to fetch again; never selected by default
	{ID: "review.ios-backups", Group: groupReview, Trash: true, Detail: detailBackups,
		Targets: []Target{{Pattern: "Library/Application Support/MobileSync/Backup", Mode: entriesOf}}},
	{ID: "review.ipsw", Group: groupReview, Detail: detailFiles,
		Targets: []Target{{Pattern: "Library/iTunes/iPhone Software Updates", Mode: entriesOf, Names: []string{"*.ipsw"}},
			{Pattern: "Library/iTunes/iPad Software Updates", Mode: entriesOf, Names: []string{"*.ipsw"}}}},
	{ID: "review.xcode-archives", Group: groupReview, Trash: true, Detail: detailArchives,
		Targets: []Target{{Pattern: "Library/Developer/Xcode/Archives/*", Mode: entriesOf, Names: []string{"*.xcarchive"}}}},
	{ID: "review.device-support", Group: groupReview, Detail: detailDeviceSupport,
		Targets: []Target{{Pattern: "Library/Developer/Xcode/*DeviceSupport", Mode: entriesOf}}},
	{ID: "review.simulators", Group: groupReview, Command: &simctlCleanup},
	{ID: "review.simulator-runtimes", Group: groupReview, Owners: []string{"com.apple.iphonesimulator", "com.apple.dt.Xcode"}, Command: &simctlRuntimesCleanup},
	{ID: "review.docker-images", Group: groupReview, Command: &dockerImagesCleanup},
	{ID: "review.podman-images", Group: groupReview, Command: &podmanImagesCleanup},
	{ID: "review.android-avd", Group: groupReview, Trash: true, Detail: detailFiles,
		Targets: []Target{{Pattern: ".android/avd", Mode: entriesOf, Names: []string{"*.avd"}}}},
	{ID: "review.installers", Group: groupReview, Trash: true, Detail: detailInstallers,
		Targets: []Target{
			{Pattern: "Downloads", Mode: recursiveFiles, Names: []string{"*.dmg", "*.pkg", "*.mpkg", "*.xip"}},
			{Pattern: "Desktop", Mode: recursiveFiles, Names: []string{"*.dmg", "*.pkg", "*.mpkg", "*.xip"}},
			{Pattern: "Documents", Mode: recursiveFiles, Names: []string{"*.dmg", "*.pkg", "*.mpkg", "*.xip"}},
		}},
	{ID: "review.partial-downloads", Group: groupReview, Trash: true, Detail: detailFiles, MinAge: 24 * time.Hour,
		Targets: []Target{{Pattern: "Downloads", Mode: entriesOf, Names: []string{"*.download", "*.crdownload", "*.part"}}}},
	{ID: "review.mail-downloads", Group: groupReview, Trash: true,
		Targets: []Target{{Pattern: "Library/Containers/com.apple.mail/Data/Library/Mail Downloads", Mode: entriesOf}}},
	// Old toolchain versions go to the Trash folder by folder; nvm and rustup
	// both delete for good, and nvm is a shell function.
	{ID: "review.node-versions", Group: groupReview, Trash: true, Detail: detailFiles, Keep: nvmKeep,
		Targets: []Target{{Pattern: ".nvm/versions/node", Mode: entriesOf}}},
	{ID: "review.rust-toolchains", Group: groupReview, Trash: true, Detail: detailFiles, Keep: rustupKeep,
		Targets: []Target{{Pattern: ".rustup/toolchains", Mode: entriesOf}}},

	// browsers: caches only, never profiles, cookies or history
	{ID: "browser.chrome", Group: groupBrowsers, Default: true, Owners: []string{"com.google.Chrome"},
		Targets: append(append([]Target{{Pattern: "Library/Caches/Google/Chrome", Mode: entriesOf}},
			chromiumProfileCaches("Library/Application Support/Google/Chrome")...),
			chromiumProfileCaches("Library/Application Support/Google/Chrome/*")...)},
	{ID: "browser.chromium", Group: groupBrowsers, Default: true, Owners: []string{"org.chromium.Chromium"},
		Targets: []Target{{Pattern: "Library/Caches/Chromium", Mode: entriesOf}}},
	{ID: "browser.edge", Group: groupBrowsers, Default: true, Owners: []string{"com.microsoft.edgemac"},
		Targets: append([]Target{{Pattern: "Library/Caches/com.microsoft.edgemac", Mode: entriesOf}, {Pattern: "Library/Caches/Microsoft Edge", Mode: entriesOf}},
			chromiumProfileCaches("Library/Application Support/Microsoft Edge/*")...)},
	{ID: "browser.brave", Group: groupBrowsers, Default: true, Owners: []string{"com.brave.Browser"},
		Targets: append([]Target{{Pattern: "Library/Caches/BraveSoftware/Brave-Browser", Mode: entriesOf}},
			chromiumProfileCaches("Library/Application Support/BraveSoftware/Brave-Browser/*")...)},
	{ID: "browser.arc", Group: groupBrowsers, Default: true, Owners: []string{"company.thebrowser.Browser"},
		Targets: append([]Target{{Pattern: "Library/Caches/company.thebrowser.Browser", Mode: entriesOf}},
			chromiumProfileCaches("Library/Application Support/Arc/User Data/*")...)},
	{ID: "browser.dia", Group: groupBrowsers, Default: true, Owners: []string{"company.thebrowser.dia"},
		Targets: []Target{{Pattern: "Library/Caches/company.thebrowser.dia", Mode: entriesOf},
			{Pattern: "Library/Caches/Dia/User Data/*/Cache", Mode: entriesOf}, {Pattern: "Library/Caches/Dia/User Data/*/Code Cache", Mode: entriesOf}}},
	{ID: "browser.safari", Group: groupBrowsers, Default: true, Owners: []string{"com.apple.Safari"},
		Targets: []Target{{Pattern: "Library/Caches/com.apple.Safari", Mode: entriesOf}}},
	{ID: "browser.firefox", Group: groupBrowsers, Default: true, Owners: []string{"org.mozilla.firefox", "app.zen-browser.zen"},
		Targets: []Target{{Pattern: "Library/Caches/Firefox/Profiles/*/cache2", Mode: entriesOf}, {Pattern: "Library/Caches/zen/Profiles/*/cache2", Mode: entriesOf}}},
	{ID: "browser.opera", Group: groupBrowsers, Default: true, Owners: []string{"com.operasoftware.Opera"},
		Targets: []Target{{Pattern: "Library/Caches/com.operasoftware.Opera", Mode: entriesOf}}},
	{ID: "browser.vivaldi", Group: groupBrowsers, Default: true, Owners: []string{"com.vivaldi.Vivaldi"},
		Targets: []Target{{Pattern: "Library/Caches/com.vivaldi.Vivaldi", Mode: entriesOf}}},
	{ID: "browser.qq", Group: groupBrowsers, Default: true, Owners: []string{"com.tencent.QQBrowser", "com.tencent.QQBrowser3"},
		Targets: []Target{{Pattern: "Library/Caches/com.tencent.QQBrowser*", Mode: entriesOf}, {Pattern: "Library/Caches/QQBrowser2", Mode: entriesOf}}},

	// apps: logs and caches inside the data folders of apps whose layout is
	// known; never messages, contacts, media, sessions or a staged update. The
	// Service Worker caches are taken for these apps only: elsewhere an
	// offline-first app may need its cache to start without a network.
	{ID: "app.lark", Group: groupApps, Owners: []string{"com.electron.lark"}, Targets: []Target{
		{Pattern: "Library/Application Support/LarkShell/sdk_storage/log", Mode: entriesOf},
		{Pattern: "Library/Application Support/LarkShell/sandbox_runtime/.cache", Mode: entriesOf},
		{Pattern: "Library/Application Support/LarkShell/aha/users/*/profile_explorer/Service Worker/CacheStorage", Mode: matched}}},
	{ID: "app.doubao-work", Group: groupApps, Owners: []string{"com.work.pc.doubao"}, Targets: []Target{
		{Pattern: "Library/Application Support/DoubaoWork/sdk_storage/log", Mode: entriesOf},
		{Pattern: "Library/Application Support/DoubaoWork/sandbox_runtime/.cache", Mode: entriesOf},
		{Pattern: "Library/Application Support/DoubaoWork/aha/users/*/profile_explorer/Service Worker/CacheStorage", Mode: matched}}},
	{ID: "app.doubao", Group: groupApps, Owners: []string{"com.bot.pc.doubao"}, Targets: []Target{
		{Pattern: "Library/Application Support/Doubao/sdk_storage/log", Mode: entriesOf},
		{Pattern: "Library/Application Support/Doubao/sandbox_runtime/.cache", Mode: entriesOf},
		{Pattern: "Library/Application Support/Doubao/aha/users/*/profile_explorer/Service Worker/CacheStorage", Mode: matched}}},
	{ID: "app.aime", Group: groupApps, Owners: []string{"com.bytedance.aime.electron"}, Targets: []Target{
		{Pattern: "Library/Application Support/Aime/Partitions/*/Service Worker/CacheStorage", Mode: matched}}},

	// updates: installers apps downloaded for their own updates
	{ID: "update.shipit", Group: groupUpdates, Default: true,
		Targets: []Target{{Pattern: "Library/Caches/*.ShipIt", Mode: matched}}},
	{ID: "update.sparkle", Group: groupUpdates, Default: true,
		Targets: []Target{{Pattern: "Library/Caches/*/org.sparkle-project.Sparkle", Mode: matched}}},
	{ID: "update.updaters", Group: groupUpdates, Default: true,
		Targets: []Target{{Pattern: "Library/Caches/*Updater", Mode: matched}, {Pattern: "Library/Caches/*.updater", Mode: matched}, {Pattern: "Library/Caches/*-updater", Mode: matched}}},

	// dev: caches developer tools fetch again on demand
	{ID: "dev.npm", Group: groupDev, Default: true, Targets: []Target{{Pattern: ".npm/_cacache", Mode: entriesOf}, {Pattern: ".npm/_logs", Mode: entriesOf}}},
	{ID: "dev.npx", Group: groupDev, Default: true, Targets: []Target{{Pattern: ".npm/_npx", Mode: entriesOf}}},
	{ID: "dev.pnpm", Group: groupDev, Default: true, Targets: []Target{{Pattern: "Library/Caches/pnpm", Mode: entriesOf}}}, // the store: dev.pnpm-store
	{ID: "dev.yarn", Group: groupDev, Default: true, Targets: []Target{{Pattern: "Library/Caches/Yarn", Mode: entriesOf}, {Pattern: ".yarn/berry/cache", Mode: entriesOf}}},
	{ID: "dev.bun", Group: groupDev, Default: true, Targets: []Target{{Pattern: ".bun/install/cache", Mode: entriesOf}}},
	{ID: "dev.corepack", Group: groupDev, Default: true, Targets: []Target{{Pattern: ".cache/node/corepack", Mode: entriesOf}}},
	{ID: "dev.node-gyp", Group: groupDev, Default: true, Targets: []Target{{Pattern: "Library/Caches/node-gyp", Mode: entriesOf}, {Pattern: ".cache/node-gyp", Mode: entriesOf}}},
	{ID: "dev.electron", Group: groupDev, Default: true, Targets: []Target{{Pattern: "Library/Caches/electron", Mode: entriesOf}, {Pattern: "Library/Caches/electron-builder", Mode: entriesOf}, {Pattern: ".cache/electron", Mode: entriesOf}}},
	{ID: "dev.typescript", Group: groupDev, Default: true, Targets: []Target{{Pattern: "Library/Caches/typescript", Mode: entriesOf}}},
	{ID: "dev.puppeteer", Group: groupDev, Targets: []Target{{Pattern: ".cache/puppeteer", Mode: entriesOf}}},
	{ID: "dev.playwright", Group: groupDev, Targets: []Target{{Pattern: "Library/Caches/ms-playwright", Mode: entriesOf}}},
	{ID: "dev.pip", Group: groupDev, Default: true, Targets: []Target{{Pattern: "Library/Caches/pip", Mode: entriesOf}}},
	{ID: "dev.uv", Group: groupDev, Default: true, Targets: []Target{{Pattern: ".cache/uv", Mode: entriesOf}}},
	{ID: "dev.poetry", Group: groupDev, Default: true, Targets: []Target{{Pattern: "Library/Caches/pypoetry/cache", Mode: entriesOf}, {Pattern: "Library/Caches/pypoetry/artifacts", Mode: entriesOf}}},
	{ID: "dev.conda", Group: groupDev, Default: true, Targets: []Target{
		{Pattern: "miniconda3/pkgs", Mode: entriesOf, Names: []string{"*.conda", "*.tar.bz2"}},
		{Pattern: "anaconda3/pkgs", Mode: entriesOf, Names: []string{"*.conda", "*.tar.bz2"}},
		{Pattern: "miniforge3/pkgs", Mode: entriesOf, Names: []string{"*.conda", "*.tar.bz2"}}}},
	{ID: "dev.cargo", Group: groupDev, Default: true, Targets: []Target{{Pattern: ".cargo/registry/cache", Mode: entriesOf}, {Pattern: ".cargo/registry/src", Mode: entriesOf}, {Pattern: ".cargo/git/checkouts", Mode: entriesOf}}},
	{ID: "dev.go-build", Group: groupDev, Default: true, Targets: []Target{{Pattern: "Library/Caches/go-build", Mode: entriesOf}}},
	{ID: "dev.go-mod", Group: groupDev, Command: &goModCleanup},
	{ID: "dev.xcode", Group: groupDev, Default: true, Owners: []string{"com.apple.dt.Xcode"},
		Targets: []Target{{Pattern: "Library/Developer/Xcode/DerivedData", Mode: entriesOf}, {Pattern: "Library/Caches/com.apple.dt.Xcode", Mode: entriesOf}}},
	{ID: "dev.simulator-caches", Group: groupDev, Default: true, Targets: []Target{{Pattern: "Library/Developer/CoreSimulator/Caches", Mode: entriesOf}}},
	{ID: "dev.cocoapods", Group: groupDev, Default: true, Targets: []Target{{Pattern: "Library/Caches/CocoaPods", Mode: entriesOf}}},
	{ID: "dev.swiftpm", Group: groupDev, Default: true, Targets: []Target{{Pattern: "Library/Caches/org.swift.swiftpm", Mode: entriesOf}}},
	{ID: "dev.carthage", Group: groupDev, Default: true, Targets: []Target{{Pattern: "Library/Caches/org.carthage.CarthageKit", Mode: entriesOf}}},
	{ID: "dev.android", Group: groupDev, Default: true, Targets: []Target{{Pattern: ".android/cache", Mode: entriesOf}, {Pattern: ".android/build-cache", Mode: entriesOf}, {Pattern: "Library/Caches/Google/AndroidStudio*", Mode: entriesOf}}},
	{ID: "dev.docker-cache", Group: groupDev, Command: &dockerBuildCacheCleanup},
	{ID: "dev.podman-cache", Group: groupDev, Command: &podmanBuildCacheCleanup},
	{ID: "dev.gradle", Group: groupDev, Targets: []Target{{Pattern: ".gradle/caches", Mode: entriesOf}}},
	{ID: "dev.maven", Group: groupDev, Targets: []Target{{Pattern: ".m2/repository", Mode: entriesOf}}},
	// Homebrew's API index and compiled code in the same folder cost a slow
	// first run to rebuild, so only downloads are cleaned.
	{ID: "dev.homebrew", Group: groupDev, Default: true, Targets: []Target{{Pattern: "Library/Caches/Homebrew/downloads", Mode: entriesOf}}, Reserve: []string{"Library/Caches/Homebrew"}},
	{ID: "dev.homebrew-old", Group: groupDev, Default: true, Command: &brewCleanup},
	{ID: "dev.pnpm-store", Group: groupDev, Default: true, Command: &pnpmPrune},
	// A second pnpm store, left by older versions or another configuration.
	// It comes after the prune row, which keeps pruning pnpm's own store when
	// that lies here. On APFS pnpm clones files out of the store without
	// touching their times, so a store in daily use can look idle; the row is
	// not preselected and goes to the Trash.
	{ID: "dev.pnpm-store-home", Group: groupDev, Trash: true, MinAge: 30 * 24 * time.Hour, Targets: []Target{{Pattern: ".pnpm-store", Mode: entriesOf}}},

	// system
	// Crash dumps Chromium and Electron apps queue for upload. Codex's desktop
	// app has been seen to write them without end (openai/codex#25921), up to
	// hundreds of gigabytes and millions of files, so they are removed rather
	// than moved to the Trash, and the queue folders stay for the app.
	{ID: crashRuleID, Group: groupSystem, Default: true, Detail: detailCrashpad, Contents: true, Targets: crashpadTargets()},
	{ID: "sys.logs", Group: groupSystem, Default: true, Targets: []Target{{Pattern: "Library/Logs", Mode: entriesOf}}},
	{ID: "sys.temp", Group: groupSystem, Default: true, MinAge: tempMinAge, Targets: []Target{{Pattern: "$TMPDIR", Mode: entriesOf}}},
	{ID: "sys.trash", Group: groupSystem, Targets: []Target{{Pattern: ".Trash", Mode: entriesOf}}},
	{ID: "sys.apple", Group: groupSystem, Default: true, Targets: []Target{{Pattern: "Library/Caches/com.apple.*", Mode: matched}}},
}

// chromiumCompiledCaches are the folders of compiled scripts and GPU shaders
// Chromium keeps in each browser profile and Electron apps keep in their
// data folder.
var chromiumCompiledCaches = []string{"Code Cache", "GPUCache", "ShaderCache", "DawnCache", "DawnGraphiteCache", "DawnWebGPUCache", "GrShaderCache", "GraphiteDawnCache"}

// chromiumProfileCaches are the cache folders Chromium keeps in each profile
// under profiles, a pattern such as ".../Google/Chrome/*".
func chromiumProfileCaches(profiles string) []Target {
	var ts []Target
	for _, d := range chromiumCompiledCaches {
		ts = append(ts, Target{Pattern: profiles + "/" + d, Mode: entriesOf}) // slash-ok: rule patterns always use slash-separated components
	}
	return ts
}

// crashRuleID is the crash dump rule; the AI tools and status pages use it too.
const crashRuleID = "sys.crashdumps"

// crashpadRoots are where apps keep their Crashpad database, one or two
// folders into Application Support (Codex/Crashpad, com.openai.codex/web/Crashpad).
var crashpadRoots = []string{"Library/Application Support/*/Crashpad", "Library/Application Support/*/*/Crashpad"}

// crashpadQueues are the folders of a Crashpad database that hold reports.
// settings.dat (the client id and upload consent) is never touched.
var crashpadQueues = []string{"pending", "completed", "new", "attachments"}

// crashpadTargets matches every Crashpad database; cleaning empties its
// report queues (Rule.Contents).
func crashpadTargets() []Target {
	var ts []Target
	for _, root := range crashpadRoots {
		ts = append(ts, Target{Pattern: root, Mode: matched})
	}
	return ts
}

// protectedPatterns are home-relative paths no rule and no generic scan
// cleans: macOS needs them, or they hold work that is not a cache.
var protectedPatterns = []string{
	"Library/Caches/com.apple.Spotlight*", "Library/Caches/com.apple.spotlight*",
	"Library/Caches/com.apple.FontRegistry*", "Library/Caches/com.apple.finder*",
	"Library/Caches/CloudKit*", "Library/Caches/pypoetry/virtualenvs*",
	"Library/Caches/org.R-project.R/R/renv*", "Library/Caches/JetBrains*",
	"Library/Caches/com.jetbrains.toolbox*", "Library/Mobile Documents*",
	".ollama/models", ".cache/huggingface", ".cache/codex-runtimes",
	"Library/Caches/llama.cpp", ".cache/llama.cpp",
}

// unselectedApps keep offline content in their caches (downloaded songs), so
// their cache rows start unselected.
var unselectedApps = map[string]bool{"com.spotify.client": true, "com.netease.163music": true, "com.tencent.qqmusicmac": true}

// chromiumCacheDirs are the cache folders Electron and Chromium apps keep in
// their Application Support folder.
var chromiumCacheDirs = slices.Concat([]string{"Cache"}, chromiumCompiledCaches, []string{"CachedData", "logs"})

// junkRules selects the host catalog without changing the macOS table.
var junkRules = func() []Rule {
	if runtime.GOOS == "windows" {
		return windowsJunkRules
	}
	return darwinJunkRules
}()
