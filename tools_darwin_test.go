package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestToolExpansionDefersEstimate keeps slow commands off the initial screen.
func TestToolExpansionDefersEstimate(t *testing.T) {
	env := testEnv(t)
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	fakeTool(t, bin, "brew", `echo "$@" >> `+shellPath(log)+`
sleep 2
echo "would free approximately 1.5GB"`)
	stageTools(t, &env, bin)
	writeFile(t, filepath.Join(env.home, ".npm/_npx/pkg"), 100)
	start := time.Now()
	specs, _ := expandItems(&env)
	for _, rule := range junkRules {
		if rule.Command != nil {
			if _, ok := env.commandClaims[rule.ID]; !ok {
				t.Errorf("missing claims snapshot for %s", rule.ID)
			}
		}
	}
	if elapsed := time.Since(start); elapsed >= time.Second {
		t.Errorf("expansion waited for dry run: %s", elapsed)
	}
	if data, err := os.ReadFile(log); err != nil && !os.IsNotExist(err) || len(data) != 0 {
		t.Errorf("expansion ran brew: %q, %v", data, err)
	}
	var pending bool
	for _, spec := range specs {
		if spec.item.ID == "dev.homebrew-old" {
			pending = spec.item.Size == -1
		}
	}
	if !pending {
		t.Error("brew item was not pending")
	}
	start = time.Now()
	items := measureItems(context.Background(), specs, env, nil, func(item JunkItem) {
		if item.ID == "dev.npx" && time.Since(start) >= time.Second {
			t.Error("ordinary measurement waited for brew")
		}
	})
	var measured bool
	for _, item := range items {
		if item.ID == "dev.homebrew-old" {
			measured = item.Size == 1610612736 && !item.Estimate
		}
	}
	if !measured {
		t.Fatalf("brew estimate missing: %+v", items)
	}
}

// TestCleanOrdinaryItemDoesNotEstimateTools avoids unselected command work.
func TestCleanOrdinaryItemDoesNotEstimateTools(t *testing.T) {
	env := testEnv(t)
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	fakeTool(t, bin, "brew", `echo "$@" >> `+shellPath(log)+`
echo "would free approximately 1GB"`)
	stageTools(t, &env, bin)
	file := filepath.Join(env.home, ".npm/_npx/pkg")
	writeFile(t, file, 100)
	res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.npx"}}, time.Time{}, cleanHooks{})
	if len(res) != 1 || res[0].Freed != 100 || exists(file) {
		t.Fatalf("ordinary clean = %+v", res)
	}
	if data, err := os.ReadFile(log); err != nil && !os.IsNotExist(err) || len(data) != 0 {
		t.Fatalf("unselected brew invoked: %q, %v", data, err)
	}
}

// TestToolEstimateSkipsLinksAndSpecialFiles measures only regular store files.
func TestToolEstimateSkipsLinksAndSpecialFiles(t *testing.T) {
	env := testEnv(t)
	bin := t.TempDir()
	root := filepath.Join(env.home, "Library/pnpm/store/v10")
	writeFile(t, filepath.Join(root, "regular"), 2000)
	other := filepath.Join(env.home, ".ssh/keep")
	writeFile(t, other, 10000)
	if err := os.Symlink(other, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeTool(t, bin, "pnpm", `case "$*" in "store path") echo `+shellPath(root)+`;; *) exit 1;; esac`)
	stageTools(t, &env, bin)
	specs, _ := expandItems(&env)
	items := measureItems(context.Background(), specs, env, nil, nil)
	if len(items) != 1 || items[0].Size != 2000 || !items[0].Estimate || !slices.Equal(items[0].Paths, []string{"~/Library/pnpm/store/v10"}) {
		t.Fatalf("store measurement = %+v", items)
	}
	if !exists(other) {
		t.Fatal("estimate modified the link target")
	}
}

// TestToolMeasurementHonorsPoolCancellation prevents estimates after cancellation.
func TestToolMeasurementHonorsPoolCancellation(t *testing.T) {
	env := testEnv(t)
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	fakeTool(t, bin, "brew", `echo "$@" >> `+shellPath(log)+`
echo "would free approximately 1GB"`)
	stageTools(t, &env, bin)
	specs, _ := expandItems(&env)
	if len(specs) != 1 {
		t.Fatalf("pending commands = %v", itemIDs(specs))
	}
	// Fill the shared pool: no estimate may start while waiting for a slot.
	sem := make(chan struct{}, 1)
	sem <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	plan := planItem(ctx, specs[0], env, sem, nil)
	if plan.item.Size != 0 || plan.item.Problem != "" || ctx.Err() == nil {
		t.Errorf("pool wait ignored cancellation: %+v, %v", plan.item, ctx.Err())
	}
	if data, err := os.ReadFile(log); err != nil && !os.IsNotExist(err) || len(data) != 0 {
		t.Fatalf("estimate invoked while pool full: %q, %v", data, err)
	}
}

// TestToolMeasurementCancelsEstimate stops a running dry run with the scan context.
func TestToolMeasurementCancelsEstimate(t *testing.T) {
	env := testEnv(t)
	bin := t.TempDir()
	marker := filepath.Join(bin, "started")
	fakeTool(t, bin, "brew", `touch `+shellPath(marker)+`
sleep 5
echo "would free approximately 1GB"`)
	stageTools(t, &env, bin)
	specs, _ := expandItems(&env)
	if len(specs) != 1 {
		t.Fatalf("pending commands = %v", itemIDs(specs))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan itemPlan, 1)
	go func() {
		done <- planItem(ctx, specs[0], env, make(chan struct{}, 1), nil)
	}()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for !exists(marker) {
		select {
		case <-tick.C:
		case <-deadline.C:
			cancel()
			<-done
			t.Fatal("estimate tool never started")
		}
	}
	start := time.Now()
	cancel()
	select {
	case plan := <-done:
		if plan.item.Size != 0 || plan.item.Problem != "" || time.Since(start) > 2*time.Second {
			t.Fatalf("estimate ignored scan cancellation: %+v after %s", plan.item, time.Since(start))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("estimate did not stop after scan cancellation")
	}
}

// TestFailedToolMeasurementKeepsRow keeps estimate failures local to their
// row: a tool whose estimate command fails or runs out of time stays listed
// without a size, saying what went wrong in the tool's own words and never
// in Go's, and a clean of it is skipped as before.
func TestFailedToolMeasurementKeepsRow(t *testing.T) {
	for _, c := range []struct {
		name, tool, script, problem, detail string
		timeout                             *time.Duration
		limit                               time.Duration
	}{
		{name: "brew", tool: "brew", script: `echo "would free approximately 1GB"; echo "Error: no space left"; echo; exit 1`, problem: "tool-failed", detail: "Error: no space left"},
		{name: "pnpm", tool: "pnpm", script: "cat >&2 <<'EOF'\n" + nodeModuleNotFound + "EOF\nexit 1", problem: "tool-failed", detail: "Error: Cannot find module '/Users/me/.cache/node/corepack/v1/pnpm/12.0.0/bin/pnpm.cjs'"},
		{name: "silent", tool: "go", script: `exit 3`, problem: "tool-failed", detail: ""},
		{name: "long", tool: "brew", script: `echo ` + strings.Repeat("错", 400) + `; exit 1`, problem: "tool-failed", detail: strings.Repeat("错", 300)},
		{name: "timeout", tool: "go", script: `sleep 5`, problem: "tool-timeout", detail: "", timeout: &goModCleanup.Timeout, limit: 200 * time.Millisecond},
		// The tool must get to print before its time runs out, even on a busy machine.
		{name: "timeout with output", tool: "go", script: "echo 'go: downloading example.com/mod v1.0.0'\nsleep 10", problem: "tool-timeout", detail: "go: downloading example.com/mod v1.0.0", timeout: &goModCleanup.Timeout, limit: 2 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := testEnv(t)
			bin := t.TempDir()
			fakeTool(t, bin, c.tool, c.script)
			stageTools(t, &env, bin)
			if c.timeout != nil {
				saved := *c.timeout
				*c.timeout = c.limit
				t.Cleanup(func() { *c.timeout = saved })
			}
			specs, _ := expandItems(&env)
			if len(specs) != 1 {
				t.Fatalf("failed tool must still start pending: %v", itemIDs(specs))
			}
			items := measureItems(context.Background(), specs, env, nil, nil)
			if len(items) != 1 || items[0].Size != 0 || items[0].Problem != c.problem || items[0].ProblemDetail != c.detail || len(items[0].Paths) != 0 {
				t.Fatalf("failed estimate = %+v, want problem %q, detail %q", items, c.problem, c.detail)
			}
			if c.name != "brew" {
				return
			}
			res := cleanJunk(context.Background(), env, []JunkSelection{{ID: items[0].ID}}, time.Time{}, cleanHooks{})
			if len(res) != 1 || res[0].Skipped != "failed" || !slices.Equal(res[0].Failed, []string{"exit status 1"}) {
				t.Fatalf("clean of a failed tool = %+v", res)
			}
		})
	}
}

// TestRefusedToolMeasurementStaysHidden: a tool that runs but names a store
// the safety checks refuse is not a tool that cannot run; its row stays
// hidden.
func TestRefusedToolMeasurementStaysHidden(t *testing.T) {
	for _, kind := range []string{"relative", "outside", "protected"} {
		t.Run(kind, func(t *testing.T) {
			env := testEnv(t)
			bin := t.TempDir()
			root := "store"
			switch kind {
			case "outside":
				root = t.TempDir()
				writeFile(t, filepath.Join(root, "data"), 100)
			case "protected":
				root = filepath.Join(env.home, ".cache/huggingface")
				writeFile(t, filepath.Join(root, "data"), 100)
			}
			fakeTool(t, bin, "pnpm", `case "$*" in "store path") echo `+shellPath(root)+`;; *) exit 1;; esac`)
			stageTools(t, &env, bin)
			specs, _ := expandItems(&env)
			items := measureItems(context.Background(), specs, env, nil, nil)
			if len(items) != 1 || items[0].ID != "dev.pnpm-store" || items[0].Size != 0 || items[0].Problem != "" || items[0].ProblemDetail != "" {
				t.Fatalf("refused store %s = %+v", root, items)
			}
		})
	}
}

// TestBrewCleanupEstimateAndRun checks the dry run, arguments and reported release.
func TestBrewCleanupEstimateAndRun(t *testing.T) {
	env := testEnv(t)
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	fakeTool(t, bin, "brew", `echo "$@" >> `+shellPath(log)+`
case "$*" in *--dry-run*) echo "==> This operation would free approximately 1.5GB of disk space." ;;
*) echo "==> This operation has freed approximately 1.5GB of disk space." ;; esac`)
	stageTools(t, &env, bin)
	specs, _ := expandItems(&env)
	var found bool
	for _, s := range specs {
		if s.item.ID == "dev.homebrew-old" {
			p := planItem(context.Background(), s, env, make(chan struct{}, 1), nil)
			found = p.item.Size == 1610612736 && len(p.entries) == 0
		}
	}
	if !found {
		t.Fatal("brew estimate missing")
	}
	res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.homebrew-old"}}, time.Time{}, cleanHooks{})
	data, _ := os.ReadFile(log)
	if len(res) != 1 || res[0].Freed != 1610612736 || !strings.Contains(string(data), "cleanup --prune=30\n") {
		t.Fatalf("result %+v, calls %q", res, data)
	}
}

// TestToolCleanupSkipsWhenBusyMissingOrHanging checks isolation from ordinary cleanup.
func TestToolCleanupSkipsWhenBusyMissingOrHanging(t *testing.T) {
	env := testEnv(t)
	bin := t.TempDir()
	fakeTool(t, bin, "go", `case "$*" in "env GOMODCACHE") echo `+shellPath(filepath.Join(env.home, "go/pkg/mod"))+`;; *) sleep 5;; esac`)
	writeFile(t, filepath.Join(env.home, "go/pkg/mod/cache/x"), 100)
	writeFile(t, filepath.Join(env.home, ".npm/_npx/x"), 100)
	stageTools(t, &env, bin)
	psCommands = func() ([]byte, error) { return []byte("/usr/libexec/gopls serve\n"), nil }
	res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.go-mod"}}, time.Time{}, cleanHooks{})
	if len(res) != 1 || res[0].Skipped != "busy" {
		t.Fatalf("gopls at work: %+v", res)
	}
	psCommands = func() ([]byte, error) { return nil, nil }
	saved := goModCleanup.Timeout
	goModCleanup.Timeout = 200 * time.Millisecond
	t.Cleanup(func() { goModCleanup.Timeout = saved })
	start := time.Now()
	res = cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.go-mod"}, {ID: "dev.npx"}}, time.Time{}, cleanHooks{})
	if len(res) != 2 || res[0].Skipped != "timeout" || res[1].Freed != 100 || time.Since(start) > 2*time.Second {
		t.Fatalf("a hanging tool must time out and allow npx: %+v (%s)", res, time.Since(start))
	}
	toolDirs = func() []string { return nil }
	res = cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.go-mod"}}, time.Time{}, cleanHooks{})
	if len(res) != 1 || res[0].Skipped != "no-tool" {
		t.Fatalf("no go: %+v", res)
	}
}

// TestParseSimctlUnavailable checks device roots and excludes available devices.
func TestParseSimctlUnavailable(t *testing.T) {
	out := []byte(`{"devices":{"runtime":[{"udid":"A","dataPath":"/Users/x/Library/Developer/CoreSimulator/Devices/A/data","isAvailable":false},{"dataPath":"/Users/x/Library/Developer/CoreSimulator/Devices/B/data","isAvailable":true}]}}`)
	if got := parseSimctlUnavailable(out); !slices.Equal(got, []string{"/Users/x/Library/Developer/CoreSimulator/Devices/A"}) {
		t.Fatalf("got %v", got)
	}
	if got := parseSimctlUnavailable([]byte(`{broken`)); len(got) != 0 {
		t.Fatalf("invalid JSON: %v", got)
	}
}

// TestFindToolUsesFixedDirectories checks executability and avoids inherited PATH.
func TestFindToolUsesFixedDirectories(t *testing.T) {
	env := testEnv(t)
	bin, other := t.TempDir(), t.TempDir()
	fakeTool(t, other, "cleanzo-test-tool", "exit 0")
	t.Setenv("PATH", other)
	stageTools(t, &env, bin)
	if got := findTool("cleanzo-test-tool"); got != "" {
		t.Fatalf("must not use inherited PATH: %s", got)
	}
	fakeTool(t, bin, "cleanzo-test-tool", "exit 0")
	if got := findTool("cleanzo-test-tool"); got != filepath.Join(bin, "cleanzo-test-tool") {
		t.Fatalf("fixed directory tool = %s", got)
	}
	if err := os.Chmod(filepath.Join(bin, "cleanzo-test-tool"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findTool("cleanzo-test-tool"); got != "" {
		t.Fatalf("not executable: %s", got)
	}
}

// TestToolDirsUsesNewestNode checks numerical version ordering for nvm.
func TestToolDirsUsesNewestNode(t *testing.T) {
	env := testEnv(t)
	for _, v := range []string{"v9.11.0", "v22.9.0", "v22.10.0"} {
		mustMkdir(t, filepath.Join(env.home, ".nvm/versions/node", v, "bin"))
	}
	dirs := toolDirs()
	if !slices.Contains(dirs, filepath.Join(env.home, ".nvm/versions/node/v22.10.0/bin")) || slices.Contains(dirs, filepath.Join(env.home, ".nvm/versions/node/v9.11.0/bin")) {
		t.Fatalf("tool directories = %v", dirs)
	}
}

// TestRunToolControlsEnvironmentAndCancellation checks Finder execution and child termination.
func TestRunToolControlsEnvironmentAndCancellation(t *testing.T) {
	bin := t.TempDir()
	fakeTool(t, bin, "brew", `printf '%s\n' "$PATH" "$HOMEBREW_NO_AUTO_UPDATE" "$HOMEBREW_NO_ANALYTICS" "$HOMEBREW_NO_ENV_HINTS"`)
	out, err := runTool(context.Background(), filepath.Join(bin, "brew"), nil, time.Second)
	if err != nil || out != bin+":/usr/bin:/bin:/usr/sbin:/sbin\n1\n1\n1\n" {
		t.Fatalf("environment = %q, %v", out, err)
	}
	fakeTool(t, bin, "hang", "sleep 5")
	ctx, cancel := context.WithCancel(context.Background())
	timer := time.AfterFunc(100*time.Millisecond, cancel)
	defer timer.Stop()
	defer cancel()
	start := time.Now()
	_, err = runTool(ctx, filepath.Join(bin, "hang"), nil, time.Minute)
	if !errors.Is(err, context.Canceled) || time.Since(start) > 2*time.Second {
		t.Fatalf("cancellation = %v after %s", err, time.Since(start))
	}
}

// TestToolRootsAreMeasured checks safe official cleanup and actual release.
func TestToolRootsAreMeasured(t *testing.T) {
	for _, c := range []struct {
		id, tool, query, cleanup string
		upper                    bool
	}{
		{"dev.pnpm-store", "pnpm", "store path", "store prune", true},
		{"dev.go-mod", "go", "env GOMODCACHE", "clean -modcache", false},
	} {
		t.Run(c.tool, func(t *testing.T) {
			env := testEnv(t)
			bin := t.TempDir()
			root := filepath.Join(env.home, "tool-store")
			file := filepath.Join(root, "data")
			writeFile(t, file, 2000)
			fakeTool(t, bin, c.tool, `case "$*" in `+shellPath(c.query)+`) echo `+shellPath(root)+`;; `+shellPath(c.cleanup)+`) rm -f `+shellPath(file)+`;; *) exit 1;; esac`)
			stageTools(t, &env, bin)
			items, _ := scanJunk(context.Background(), env, nil, nil)
			if len(items) != 1 || items[0].ID != c.id || items[0].Size != 2000 || items[0].Estimate != c.upper {
				t.Fatalf("items = %+v", items)
			}
			res := cleanJunk(context.Background(), env, []JunkSelection{{ID: c.id}}, time.Time{}, cleanHooks{})
			if len(res) != 1 || res[0].Freed != 2000 || exists(file) {
				t.Fatalf("actual release = %+v", res)
			}
		})
	}
}

// TestToolRootsRetainRootGuards blocks protected flags and special roots.
func TestToolRootsRetainRootGuards(t *testing.T) {
	for _, kind := range []string{"fifo", "locked"} {
		t.Run(kind, func(t *testing.T) {
			env := testEnv(t)
			root := filepath.Join(env.home, "store")
			if kind == "fifo" {
				if err := syscall.Mkfifo(root, 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				writeFile(t, filepath.Join(root, "cache"), 100)
				if err := syscall.Chflags(root, 0x2); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { syscall.Chflags(root, 0) })
			}
			if _, err := env.toolRootsSize([]string{root}); !errors.Is(err, errBlocked) {
				t.Fatalf("unguarded %s root: %v", kind, err)
			}
		})
	}
}

// TestToolCleanupRejectsUnsafeRoots checks home, protected and linked stores.
func TestToolCleanupRejectsUnsafeRoots(t *testing.T) {
	for _, kind := range []string{"outside", "home", "protected", "link"} {
		t.Run(kind, func(t *testing.T) {
			env := testEnv(t)
			bin := t.TempDir()
			root := t.TempDir()
			switch kind {
			case "home":
				root = env.home
			case "protected":
				root = filepath.Join(env.home, ".cache/huggingface")
			case "link":
				link := filepath.Join(env.home, "store")
				if err := os.Symlink(root, link); err != nil {
					t.Fatal(err)
				}
				root = link
			}
			writeFile(t, filepath.Join(root, "data"), 100)
			log := filepath.Join(bin, "called")
			fakeTool(t, bin, "pnpm", `case "$*" in "store path") echo `+shellPath(root)+`;; *) touch `+shellPath(log)+`;; esac`)
			stageTools(t, &env, bin)
			res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.pnpm-store"}}, time.Time{}, cleanHooks{})
			if exists(log) || len(res) != 1 || res[0].Skipped != "failed" {
				t.Fatalf("unsafe store %s: %+v", root, res)
			}
		})
	}
}

// TestToolFailureContinuesAndUsageFailsClosed checks failure output and safety probes.
func TestToolFailureContinuesAndUsageFailsClosed(t *testing.T) {
	env := testEnv(t)
	bin := t.TempDir()
	fakeTool(t, bin, "brew", `case "$*" in *--dry-run*) echo "would free approximately 1GB";; *) printf 'Error: Permission denied @ apply2files - /opt/homebrew/Cellar/x\nPlease report this issue:\n  https://docs.brew.sh/Troubleshooting\n'; exit 2;; esac`)
	stageTools(t, &env, bin)
	writeFile(t, filepath.Join(env.home, ".npm/_npx/x"), 100)
	res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.homebrew-old"}, {ID: "dev.npx"}}, time.Time{}, cleanHooks{})
	if len(res) != 2 || res[0].Skipped != "failed" || !slices.Equal(res[0].Failed, []string{"Error: Permission denied @ apply2files - /opt/homebrew/Cellar/x"}) || res[1].Freed != 100 {
		t.Fatalf("failure isolation = %+v", res)
	}
	psCommands = func() ([]byte, error) { return nil, errors.New("cannot list processes") }
	res = cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.homebrew-old"}}, time.Time{}, cleanHooks{})
	if res[0].Skipped != "busy" {
		t.Fatalf("failed ps: %+v", res)
	}
	psCommands = func() ([]byte, error) { return nil, nil }
	env.guard.failed = true
	res = cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.homebrew-old"}}, time.Time{}, cleanHooks{})
	if res[0].Skipped != "busy" {
		t.Fatalf("failed usage guard: %+v", res)
	}
}

// TestSimulatorCleanupUsesDeviceRoots checks unavailable devices and running Simulator.
func TestSimulatorCleanupUsesDeviceRoots(t *testing.T) {
	env := testEnv(t)
	env.apps.keys["com.apple.dt.xcode"] = appRef{BundleID: "com.apple.dt.Xcode", Name: "Xcode"}
	bin := t.TempDir()
	root := filepath.Join(env.home, "Library/Developer/CoreSimulator/Devices/A")
	writeFile(t, filepath.Join(root, "data/x"), 500)
	json := `{"devices":{"runtime":[{"dataPath":` + strconv.Quote(filepath.Join(root, "data")) + `,"isAvailable":false}]}}`
	fakeTool(t, bin, "xcrun", `case "$*" in "simctl list devices unavailable -j") echo `+shellPath(json)+`;; "simctl delete unavailable") rm -rf `+shellPath(root)+`;; *) exit 1;; esac`)
	stageTools(t, &env, bin)
	specs, _ := expandItems(&env)
	if !slices.Contains(itemIDs(specs), "review.simulators") {
		t.Fatalf("missing simulators: %v", itemIDs(specs))
	}
	env.guard.running["com.apple.iphonesimulator"] = true
	specs, _ = expandItems(&env)
	for _, spec := range specs {
		if spec.item.ID == "review.simulators" && (spec.item.Size != -1 || !spec.item.Running) {
			t.Errorf("running simulator must start pending: %+v", spec.item)
		}
	}
	res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "review.simulators"}}, time.Time{}, cleanHooks{})
	if res[0].Skipped != "running" || !exists(root) {
		t.Fatalf("running simulator: %+v", res)
	}
	delete(env.guard.running, "com.apple.iphonesimulator")
	res = cleanJunk(context.Background(), env, []JunkSelection{{ID: "review.simulators"}}, time.Time{}, cleanHooks{})
	if res[0].Freed != 500 || exists(root) {
		t.Fatalf("simulator release: %+v", res)
	}
}

// TestToolCleanupSkipsLinkedEntries leaves link handling to the official tool.
func TestToolCleanupSkipsLinkedEntries(t *testing.T) {
	env := testEnv(t)
	bin := t.TempDir()
	root := filepath.Join(env.home, "store")
	writeFile(t, filepath.Join(root, "cache"), 100)
	other := filepath.Join(env.home, "Documents/keep")
	writeFile(t, other, 100)
	if err := os.Symlink(other, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(bin, "called")
	fakeTool(t, bin, "pnpm", `case "$*" in "store path") echo `+shellPath(root)+`;; *) touch `+shellPath(log)+`;; esac`)
	stageTools(t, &env, bin)
	res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.pnpm-store"}}, time.Time{}, cleanHooks{})
	if !exists(log) || len(res) != 1 || res[0].Skipped != "" || res[0].Freed != 0 || !exists(other) {
		t.Fatalf("tool cleanup with linked entries: %+v", res)
	}
}

// TestToolCleanupRespectsPriorClaims prevents an ignored rule from leaking into a command.
func TestToolCleanupRespectsPriorClaims(t *testing.T) {
	for _, kind := range []string{"same", "ancestor", "descendant"} {
		t.Run(kind, func(t *testing.T) {
			env := testEnv(t)
			bin := t.TempDir()
			root := filepath.Join(env.home, "Library/Caches/pnpm")
			writeFile(t, filepath.Join(root, "data"), 100)
			if kind == "ancestor" {
				root = filepath.Dir(root)
			} else if kind == "descendant" {
				root = filepath.Join(root, "nested")
				writeFile(t, filepath.Join(root, "data"), 100)
			}
			log := filepath.Join(bin, "called")
			fakeTool(t, bin, "pnpm", `case "$*" in "store path") echo `+shellPath(root)+`;; *) touch `+shellPath(log)+`;; esac`)
			stageTools(t, &env, bin)
			env.settings.Ignored = []string{"dev.pnpm"}
			specs, _ := expandItems(&env)
			var measured bool
			for _, item := range measureItems(context.Background(), specs, env, nil, nil) {
				if item.ID == "dev.pnpm-store" {
					measured = true
					if item.Size != 0 || item.Problem != "" {
						t.Errorf("overlapping estimate must be hidden: %+v", item)
					}
				}
			}
			if !measured {
				t.Error("overlapping command was not measured")
			}
			res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.pnpm-store"}}, time.Time{}, cleanHooks{})
			if exists(log) || len(res) != 1 || res[0].Skipped != "failed" {
				t.Fatalf("overlapping command executed: %+v", res)
			}
		})
	}
}

// TestToolCleanupRefusesUnwalkedInstallerFolders: a clean walks the
// installer folders only for a selected row that reaches into them, and a
// command's folders are known only when it runs. A command whose folders
// overlap a folder left unwalked is refused, as it is when the walk finds an
// installer there.
func TestToolCleanupRefusesUnwalkedInstallerFolders(t *testing.T) {
	for _, kind := range []string{"installer", "no-installer"} {
		t.Run(kind, func(t *testing.T) {
			env := testEnv(t)
			bin := t.TempDir()
			root := filepath.Join(env.home, "Downloads", "pnpm-store")
			writeFile(t, filepath.Join(root, "data"), 100)
			installer := filepath.Join(root, "Tool.dmg")
			if kind == "installer" {
				writeFile(t, installer, 100)
			}
			log := filepath.Join(bin, "called")
			fakeTool(t, bin, "pnpm", `case "$*" in "store path") echo `+shellPath(root)+`;; *) touch `+shellPath(log)+`;; esac`)
			stageTools(t, &env, bin)
			res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.pnpm-store"}}, time.Time{}, cleanHooks{})
			if exists(log) || len(res) != 1 || res[0].Skipped != "failed" || !slices.Equal(res[0].Failed, []string{"blocked"}) {
				t.Fatalf("a command ran in an unwalked installer folder: %+v", res)
			}
			if kind == "installer" && !exists(installer) {
				t.Fatal("the installer is gone")
			}
		})
	}
}

// TestIgnoredToolDoesNotEstimate preserves catalog claims without querying hidden tools.
func TestIgnoredToolDoesNotEstimate(t *testing.T) {
	env := testEnv(t)
	bin := t.TempDir()
	root := filepath.Join(env.home, "Library/Caches/pnpm")
	writeFile(t, filepath.Join(root, "cache"), 100)
	log := filepath.Join(bin, "calls")
	fakeTool(t, bin, "pnpm", `echo "$@" >> `+shellPath(log)+`
echo `+shellPath(root))
	stageTools(t, &env, bin)
	env.settings.Ignored = []string{"dev.pnpm", "dev.pnpm-store"}
	specs, _ := expandItems(&env)
	if len(specs) != 0 {
		t.Fatalf("ignored rules leaked store: %v", itemIDs(specs))
	}
	env.settings.Ignored = nil
	env.settings.DisabledGroups = []string{"dev"}
	specs, _ = expandItems(&env)
	if len(specs) != 0 {
		t.Fatalf("disabled rules leaked store: %v", itemIDs(specs))
	}
	if data, err := os.ReadFile(log); err != nil && !os.IsNotExist(err) || len(data) != 0 {
		t.Fatalf("hidden tool estimated: %q, %v", data, err)
	}
}

// TestToolCleanupRechecksUsageAfterEstimate protects apps and tools started during estimation.
func TestToolCleanupRechecksUsageAfterEstimate(t *testing.T) {
	for _, kind := range []string{"owner", "process", "open"} {
		t.Run(kind, func(t *testing.T) {
			env := testEnv(t)
			bin := t.TempDir()
			root := filepath.Join(env.home, "store")
			writeFile(t, filepath.Join(root, "cache"), 100)
			log := filepath.Join(bin, "called")
			fakeTool(t, bin, "pnpm", `case "$*" in "store path") echo `+shellPath(root)+`;; *) touch `+shellPath(log)+`;; esac`)
			stageTools(t, &env, bin)
			var changed bool
			psCommands = func() ([]byte, error) {
				if changed && kind == "process" {
					return []byte("/opt/homebrew/bin/pnpm install\n"), nil
				}
				return nil, nil
			}
			env.refreshGuard = func() *usageGuard {
				g := &usageGuard{running: map[string]bool{}}
				if changed && kind == "owner" {
					g.running["com.test.pnpm-owner"] = true
				}
				if changed && kind == "open" {
					g.open = []string{canonical(filepath.Join(root, "cache"))}
				}
				return g
			}
			// Give this command an owner for the fresh-guard boundary test.
			for i := range junkRules {
				if junkRules[i].ID == "dev.pnpm-store" {
					saved := junkRules[i].Owners
					junkRules[i].Owners = []string{"com.test.pnpm-owner"}
					t.Cleanup(func() { junkRules[i].Owners = saved })
				}
			}
			res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.pnpm-store"}}, time.Time{}, cleanHooks{checking: func(string, string) { changed = true }})
			want := "busy"
			if kind == "owner" {
				want = "running"
			}
			if exists(log) || len(res) != 1 || res[0].Skipped != want {
				t.Fatalf("started during estimate (%s): %+v", kind, res)
			}
		})
	}
}

// TestRunToolEndsChildrenAfterLeaderExit prevents writes after a failed command returns.
func TestRunToolEndsChildrenAfterLeaderExit(t *testing.T) {
	bin := t.TempDir()
	marker := filepath.Join(bin, "late-write")
	fakeTool(t, bin, "background", `(sleep 1; touch `+shellPath(marker)+`) &
exit 0`)
	_, err := runTool(context.Background(), filepath.Join(bin, "background"), nil, 5*time.Second)
	if !errors.Is(err, exec.ErrWaitDelay) {
		t.Fatalf("background pipe owner: %v", err)
	}
	time.Sleep(1500 * time.Millisecond)
	if exists(marker) {
		t.Fatal("child wrote after the command had returned")
	}
}

// TestToolCleanupSkipsSpecialEntries leaves FIFO handling to the official tool.
func TestToolCleanupSkipsSpecialEntries(t *testing.T) {
	env := testEnv(t)
	bin := t.TempDir()
	root := filepath.Join(env.home, "store")
	writeFile(t, filepath.Join(root, "cache"), 100)
	if err := syscall.Mkfifo(filepath.Join(root, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(bin, "called")
	fakeTool(t, bin, "pnpm", `case "$*" in "store path") echo `+shellPath(root)+`;; *) touch `+shellPath(log)+`;; esac`)
	stageTools(t, &env, bin)
	res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.pnpm-store"}}, time.Time{}, cleanHooks{})
	if !exists(log) || len(res) != 1 || res[0].Skipped != "" || res[0].Freed != 0 || !exists(filepath.Join(root, "fifo")) {
		t.Fatalf("tool cleanup with special entries: %+v", res)
	}
}

// TestToolRootsCountClonesOnce sizes a tool's store by what its cleanup
// gives back: a file cloned into a project frees nothing when the store's
// copy goes.
func TestToolRootsCountClonesOnce(t *testing.T) {
	env := testEnv(t)
	bin := t.TempDir()
	root := filepath.Join(env.home, "tool-store")
	shared, own := filepath.Join(root, "shared"), filepath.Join(root, "own")
	inProject := filepath.Join(env.home, "proj/node_modules/shared")
	writeFile(t, shared, 3000)
	writeFile(t, own, 700)
	cloneFile(t, shared, inProject)
	fakeTool(t, bin, "pnpm", `case "$*" in "store path") echo `+shellPath(root)+`;; "store prune") rm -f `+shellPath(shared)+` `+shellPath(own)+`;; *) exit 1;; esac`)
	stageTools(t, &env, bin)

	items, _ := scanJunk(context.Background(), env, nil, nil)
	if len(items) != 1 || items[0].ID != "dev.pnpm-store" || items[0].Size != 700 || !items[0].Estimate {
		t.Fatalf("items = %+v, want dev.pnpm-store at 700", items)
	}
	res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.pnpm-store"}}, time.Time{}, cleanHooks{})
	if len(res) != 1 || res[0].Freed != 700 || exists(own) || !exists(inProject) {
		t.Fatalf("result = %+v", res)
	}
}

func TestDockerCleanupEstimateRunAndDaemonDown(t *testing.T) {
	env := testEnv(t)
	bin := t.TempDir()
	log := filepath.Join(bin, "docker.calls")
	fakeTool(t, bin, "docker", `echo "$@" >> `+shellPath(log)+`
case "$1 $2" in
"system df") printf '{"Type":"Images","Reclaimable":"500MB"}\n{"Type":"Build Cache","Reclaimable":"2.5GB (100%%)"}\n' ;;
"images --filter") printf '300MB\n200MB\n' ;;
"builder prune") echo "Total reclaimed space: 2.5GB" ;;
"image prune") echo "Total reclaimed space: 500MB" ;;
*) exit 1 ;;
esac`)
	stageTools(t, &env, bin)

	items, _ := scanJunk(context.Background(), env, nil, nil)
	got := map[string]JunkItem{}
	for _, it := range items {
		got[it.ID] = it
	}
	if it := got["dev.docker-cache"]; it.Size != 2500000000 || !it.Estimate || it.Default {
		t.Fatalf("dev.docker-cache = %+v", it)
	}
	if it := got["review.docker-images"]; it.Size != 500000000 || !it.Estimate || it.Default {
		t.Fatalf("review.docker-images = %+v", it)
	}

	psCommands = func() ([]byte, error) { return []byte("docker build .\n"), nil }
	if res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.docker-cache"}}, time.Time{}, cleanHooks{}); res[0].Skipped != "busy" {
		t.Fatalf("busy docker clean = %+v", res)
	}

	psCommands = func() ([]byte, error) { return nil, nil }
	res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.docker-cache"}, {ID: "review.docker-images"}}, time.Time{}, cleanHooks{})
	if len(res) != 2 || res[0].Freed != 2500000000 || res[1].Freed != 500000000 {
		t.Fatalf("docker clean = %+v", res)
	}

	// Stopped daemon must return 0 size and no problem error instead of tool-failed.
	fakeTool(t, bin, "docker", `echo "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?" >&2; exit 1`)
	items, _ = scanJunk(context.Background(), env, nil, nil)
	for _, it := range items {
		if (it.ID == "dev.docker-cache" || it.ID == "review.docker-images") && (it.Size != 0 || it.Problem != "" || it.ProblemDetail != "") {
			t.Fatalf("stopped docker daemon must stay hidden, got %+v", it)
		}
	}
}

func TestPodmanCleanupEstimateAndRun(t *testing.T) {
	env := testEnv(t)
	bin := t.TempDir()
	state := filepath.Join(bin, "pruned")
	fakeTool(t, bin, "podman", `case "$1 $2" in
"system df")
  if [ -f `+shellPath(state)+` ]; then
    echo '[{"Type":"Build Cache","RawReclaimable":0}]'
  else
    echo '[{"Type":"Build Cache","RawReclaimable":1234567}]'
  fi ;;
"images --filter")
  if [ -f `+shellPath(state)+`.img ]; then
    echo ""
  else
    echo "400MB"
  fi ;;
"builder prune") touch `+shellPath(state)+` ;;
"image prune") touch `+shellPath(state)+`.img ;;
*) exit 1 ;;
esac`)
	stageTools(t, &env, bin)

	items, _ := scanJunk(context.Background(), env, nil, nil)
	got := map[string]JunkItem{}
	for _, it := range items {
		got[it.ID] = it
	}
	if it := got["dev.podman-cache"]; it.Size != 1234567 {
		t.Fatalf("dev.podman-cache = %+v", it)
	}
	if it := got["review.podman-images"]; it.Size != 400000000 {
		t.Fatalf("review.podman-images = %+v", it)
	}
	res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "dev.podman-cache"}, {ID: "review.podman-images"}}, time.Time{}, cleanHooks{})
	if len(res) != 2 || res[0].Freed != 1234567 || res[1].Freed != 400000000 {
		t.Fatalf("podman clean = %+v", res)
	}
}

func TestSimctlRuntimesCleanup(t *testing.T) {
	env := testEnv(t)
	env.apps.keys["com.apple.dt.xcode"] = appRef{BundleID: "com.apple.dt.Xcode", Name: "Xcode"}
	bin := t.TempDir()
	deleted := filepath.Join(bin, "deleted")
	oldTS := time.Now().Add(-45 * 24 * time.Hour).UTC().Format(time.RFC3339)
	newTS := time.Now().Add(-2 * 24 * time.Hour).UTC().Format(time.RFC3339)
	fakeTool(t, bin, "xcrun", `case "$*" in
"simctl list devices unavailable -j") echo '{"devices":{}}' ;;
"simctl runtime list -j")
  if [ -f `+shellPath(deleted)+` ]; then
    echo '{"new":{"deletable":true,"sizeBytes":2000,"lastUsedAt":"`+newTS+`"}}'
  else
    echo '{"old":{"deletable":true,"sizeBytes":9000,"lastUsedAt":"`+oldTS+`"},"new":{"deletable":true,"sizeBytes":2000,"lastUsedAt":"`+newTS+`"},"sys":{"deletable":false,"sizeBytes":5000,"lastUsedAt":"`+oldTS+`"}}'
  fi ;;
"simctl runtime delete --notUsedSinceDays 30") touch `+shellPath(deleted)+` ;;
*) exit 1 ;;
esac`)
	stageTools(t, &env, bin)

	items, _ := scanJunk(context.Background(), env, nil, nil)
	var rt *JunkItem
	for i := range items {
		if items[i].ID == "review.simulator-runtimes" {
			rt = &items[i]
		}
	}
	if rt == nil || rt.Size != 9000 || rt.Default || rt.Estimate {
		t.Fatalf("review.simulator-runtimes = %+v", rt)
	}

	env.guard.running["com.apple.iphonesimulator"] = true
	if res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "review.simulator-runtimes"}}, time.Time{}, cleanHooks{}); res[0].Skipped != "running" {
		t.Fatalf("running simulator = %+v", res)
	}
	delete(env.guard.running, "com.apple.iphonesimulator")
	res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "review.simulator-runtimes"}}, time.Time{}, cleanHooks{})
	if len(res) != 1 || res[0].Freed != 9000 || !exists(deleted) {
		t.Fatalf("runtime clean = %+v", res)
	}
}
