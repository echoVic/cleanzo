package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// toolCommand describes an official cleanup and its size estimate.
type toolCommand struct {
	Tool     string
	Args     []string
	Busy     []string
	Timeout  time.Duration
	Estimate func(env junkEnv, tool string) (size int64, upper bool, roots []string, err error)
	// Freed computes reclaimed bytes after Args succeeds when the tool manages
	// storage outside user-home folders (brew, docker, podman, simctl runtime).
	Freed func(env junkEnv, tool string, before int64, out string) int64
}

// toolFailure is an estimate whose tool command failed or ran out of time.
// It reads as the command's error; line is the line of the tool's output
// that says what went wrong, empty when none does.
type toolFailure struct {
	err  error
	line string
}

func (f *toolFailure) Error() string { return f.err.Error() }
func (f *toolFailure) Unwrap() error { return f.err }

// toolLineLimit is how many characters of a failed tool's line a row keeps.
const toolLineLimit = 300

// toolNoise matches output lines that never say what went wrong: stack
// frames, Node's version trailer, caret markers under a source line, lines
// of brackets and braces alone, Node's internal source locations, and a
// shell script's report of the child that the timeout killed.
var toolNoise = regexp.MustCompile(`^(\s+at |\s*Node\.js v\d|\s*\^+\s*$|[\s\[\](){},;]*$|\s*node:internal/|.*: line \d+:\s+\d+ (Killed|Terminated))`)

// toolOutputLine picks the line of a failed tool's output that says what
// went wrong: the last one naming an error ("Error", "error", an ERR_ code),
// or else the last line that is not noise. Lines inside an object or list
// the tool printed (a line ending in "{" or "[" up to its closing line or a
// blank line) are details of the line that opened it, which stands for them
// without its opening bracket. It returns "" when no line is left.
func toolOutputLine(out string) string {
	var named, last string
	depth := 0
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		// A printed object has no blank line; one ends a line that only
		// looked like an opening, such as source code Node quotes.
		if line == "" {
			depth = 0
			continue
		}
		inside := depth > 0
		if strings.HasPrefix(line, "}") || strings.HasPrefix(line, "]") {
			depth = max(0, depth-1)
		}
		opens := strings.HasSuffix(line, "{") || strings.HasSuffix(line, "[")
		if opens {
			depth++
		}
		if inside || toolNoise.MatchString(raw) {
			continue
		}
		if opens {
			line = strings.TrimRight(line, " \t{[:")
		}
		if line == "" {
			continue
		}
		last = line
		if strings.Contains(strings.ToLower(line), "error") || strings.Contains(line, "ERR_") {
			named = line
		}
	}
	if named != "" {
		return named
	}
	return last
}

// estimateError makes a failed estimate command carry the line of the
// tool's output that says what went wrong, cut to toolLineLimit characters.
// A command the safety checks refused is not the tool failing and is
// returned as it is.
func estimateError(out string, err error) error {
	if err == nil || errors.Is(err, errBlocked) {
		return err
	}
	line := toolOutputLine(out)
	if r := []rune(line); len(r) > toolLineLimit {
		line = string(r[:toolLineLimit])
	}
	return &toolFailure{err: err, line: line}
}

// runEstimate runs a tool's read-only estimate command; a failure carries
// the tool's line (see estimateError).
func runEstimate(ctx context.Context, tool string, args []string, timeout time.Duration) (string, error) {
	out, err := runTool(ctx, tool, args, timeout)
	return out, estimateError(out, err)
}

// brewCleanup lets Homebrew remove old versions and downloads.
var brewCleanup = toolCommand{
	Tool: "brew", Args: []string{"cleanup", "--prune=30"}, Busy: []string{"Homebrew/brew.rb", "Homebrew/brew.sh"}, Timeout: 5 * time.Minute,
	Estimate: func(env junkEnv, tool string) (int64, bool, []string, error) {
		out, err := runEstimate(env.toolContext(), tool, []string{"cleanup", "--prune=30", "--dry-run"}, 5*time.Minute)
		return parseBrewFreed(out), false, nil, err
	},
	Freed: func(_ junkEnv, _ string, _ int64, out string) int64 {
		return parseBrewFreed(out)
	},
}

// pnpmPrune lets pnpm remove unused packages from its store.
var pnpmPrune = toolCommand{
	Tool: "pnpm", Args: []string{"store", "prune"}, Busy: []string{"/pnpm ", "/pnpm\n", "pnpm.cjs", "pnpm.mjs", "/pnpm.js"}, Timeout: 5 * time.Minute,
	Estimate: func(env junkEnv, tool string) (int64, bool, []string, error) {
		size, roots, err := estimateToolFolder(env, tool, []string{"store", "path"}, 5*time.Minute)
		return size, true, roots, err
	},
}

// goModCleanup lets Go remove the module cache, including read-only modules.
var goModCleanup = toolCommand{
	Tool: "go", Args: []string{"clean", "-modcache"}, Busy: []string{"/go ", "/go\n", "gopls"}, Timeout: 5 * time.Minute,
	Estimate: func(env junkEnv, tool string) (int64, bool, []string, error) {
		size, roots, err := estimateToolFolder(env, tool, []string{"env", "GOMODCACHE"}, 5*time.Minute)
		return size, false, roots, err
	},
}

// windowsPnpmPrune uses native Windows executable and script command names.
var windowsPnpmPrune = func() toolCommand {
	c := pnpmPrune
	c.Busy = []string{"/pnpm.exe", "/pnpm.cmd", "pnpm.cjs", "pnpm.mjs", "corepack/dist/pnpm.js", "/pnpm.js"}
	return c
}()

// windowsGoModCleanup keeps the Go estimator and recognizes Windows command lines.
var windowsGoModCleanup = func() toolCommand {
	c := goModCleanup
	c.Busy = []string{"/go.exe", "gopls"}
	return c
}()

// simctlCleanup lets Xcode remove devices whose runtimes are unavailable.
var simctlCleanup = toolCommand{
	Tool: "xcrun", Args: []string{"simctl", "delete", "unavailable"}, Timeout: 2 * time.Minute,
	Estimate: func(env junkEnv, tool string) (int64, bool, []string, error) {
		if _, ok := env.apps.lookup("com.apple.dt.Xcode"); !ok {
			return 0, false, nil, errBlocked
		}
		out, err := runEstimate(env.toolContext(), tool, []string{"simctl", "list", "devices", "unavailable", "-j"}, 2*time.Minute)
		if err != nil {
			return 0, false, nil, err
		}
		var devices struct {
			Devices map[string][]json.RawMessage `json:"devices"`
		}
		if json.Unmarshal([]byte(out), &devices) != nil {
			return 0, false, nil, errors.New("failed")
		}
		roots := parseSimctlUnavailable([]byte(out))
		base := canonical(filepath.Join(env.home, "Library/Developer/CoreSimulator/Devices"))
		for _, root := range roots {
			if canonical(filepath.Dir(root)) != base {
				return 0, false, nil, errBlocked
			}
		}
		size, err := env.toolRootsSize(roots)
		return size, false, roots, err
	},
}

// dockerBusyPatterns matches active container builds and registry transfers.
var dockerBusyPatterns = []string{"docker build", "docker-buildx", "buildx build", "docker compose build", "docker pull", "docker push"}

// podmanBusyPatterns matches active Podman builds and registry transfers.
var podmanBusyPatterns = []string{"podman build", "podman pull", "podman push"}

// dockerBuildCacheCleanup lets Docker / OrbStack / Colima prune buildx cache.
// Never touches named volumes.
var dockerBuildCacheCleanup = toolCommand{
	Tool: "docker", Args: []string{"builder", "prune", "-f"}, Busy: dockerBusyPatterns, Timeout: 5 * time.Minute,
	Estimate: func(env junkEnv, tool string) (int64, bool, []string, error) {
		size, err := estimateContainerDF(env, tool, "Build Cache")
		return size, true, nil, err
	},
	Freed: func(env junkEnv, tool string, before int64, out string) int64 {
		if n, ok := parseDockerReclaimed(out); ok {
			return n
		}
		after, err := estimateContainerDF(env, tool, "Build Cache")
		if err != nil {
			return 0
		}
		return max(0, before-after)
	},
}

// dockerImagesCleanup prunes dangling (<none>) images only; never prunes -a or volumes.
var dockerImagesCleanup = toolCommand{
	Tool: "docker", Args: []string{"image", "prune", "-f"}, Busy: dockerBusyPatterns, Timeout: 5 * time.Minute,
	Estimate: func(env junkEnv, tool string) (int64, bool, []string, error) {
		size, err := estimateDanglingImages(env, tool)
		return size, true, nil, err
	},
	Freed: func(env junkEnv, tool string, before int64, out string) int64 {
		if n, ok := parseDockerReclaimed(out); ok {
			return n
		}
		after, err := estimateDanglingImages(env, tool)
		if err != nil {
			return 0
		}
		return max(0, before-after)
	},
}

// podmanBuildCacheCleanup prunes Podman builder cache. Never touches volumes.
var podmanBuildCacheCleanup = toolCommand{
	Tool: "podman", Args: []string{"builder", "prune", "-f"}, Busy: podmanBusyPatterns, Timeout: 5 * time.Minute,
	Estimate: func(env junkEnv, tool string) (int64, bool, []string, error) {
		size, err := estimateContainerDF(env, tool, "Build Cache")
		return size, true, nil, err
	},
	Freed: func(env junkEnv, tool string, before int64, out string) int64 {
		if n, ok := parseDockerReclaimed(out); ok {
			return n
		}
		after, err := estimateContainerDF(env, tool, "Build Cache")
		if err != nil {
			return 0
		}
		return max(0, before-after)
	},
}

// podmanImagesCleanup prunes Podman dangling images only; never touches volumes.
var podmanImagesCleanup = toolCommand{
	Tool: "podman", Args: []string{"image", "prune", "-f"}, Busy: podmanBusyPatterns, Timeout: 5 * time.Minute,
	Estimate: func(env junkEnv, tool string) (int64, bool, []string, error) {
		size, err := estimateDanglingImages(env, tool)
		return size, true, nil, err
	},
	Freed: func(env junkEnv, tool string, before int64, out string) int64 {
		if n, ok := parseDockerReclaimed(out); ok {
			return n
		}
		after, err := estimateDanglingImages(env, tool)
		if err != nil {
			return 0
		}
		return max(0, before-after)
	},
}

// Windows variants recognize .exe process names when normalized to lowercase.
var (
	windowsDockerBuildCacheCleanup = withWindowsBusy(dockerBuildCacheCleanup, "docker.exe")
	windowsDockerImagesCleanup     = withWindowsBusy(dockerImagesCleanup, "docker.exe")
	windowsPodmanBuildCacheCleanup = withWindowsBusy(podmanBuildCacheCleanup, "podman.exe")
	windowsPodmanImagesCleanup     = withWindowsBusy(podmanImagesCleanup, "podman.exe")
)

func withWindowsBusy(c toolCommand, exe string) toolCommand {
	win := make([]string, 0, len(c.Busy)+6)
	for _, verb := range []string{"build", "pull", "push"} {
		win = append(win, exe+" "+verb, exe+`" `+verb)
	}
	c.Busy = append(win, c.Busy...)
	return c
}

// simctlRuntimesCleanup lets CoreSimulatorService delete unused Xcode Simulator runtimes (>30 days, no sudo).
var simctlRuntimesCleanup = toolCommand{
	Tool: "xcrun", Args: []string{"simctl", "runtime", "delete", "--notUsedSinceDays", "30"}, Timeout: 5 * time.Minute,
	Estimate: func(env junkEnv, tool string) (int64, bool, []string, error) {
		size, err := estimateSimctlRuntimes(env, tool)
		return size, false, nil, err
	},
	Freed: func(env junkEnv, tool string, before int64, _ string) int64 {
		after, err := estimateSimctlRuntimes(env, tool)
		if err != nil {
			return 0
		}
		return max(0, before-after)
	},
}

// estimateSimctlRuntimes sums deletable Simulator runtimes unused for more than 30 days.
func estimateSimctlRuntimes(env junkEnv, tool string) (int64, error) {
	if _, ok := env.apps.lookup("com.apple.dt.Xcode"); !ok {
		return 0, errBlocked
	}
	out, err := runTool(env.toolContext(), tool, []string{"simctl", "runtime", "list", "-j"}, 2*time.Minute)
	if err != nil {
		lower := strings.ToLower(out)
		if strings.Contains(lower, "unrecognized") || strings.Contains(lower, "unknown command") || strings.Contains(lower, "usage:") {
			return 0, errBlocked
		}
		return 0, estimateError(out, err)
	}
	total, ok := parseSimctlUnusedRuntimes([]byte(out), now().Add(-30*24*time.Hour))
	if !ok {
		return 0, estimateError(out, errors.New("failed"))
	}
	return total, nil
}

// nodeVersion reads the numerical parts of an nvm version directory.
func nodeVersion(bin string) []int {
	var parts []int
	for _, part := range strings.Split(strings.TrimPrefix(filepath.Base(filepath.Dir(bin)), "v"), ".") {
		n, _ := strconv.Atoi(part)
		parts = append(parts, n)
	}
	return parts
}

// toolBusy fails closed when process commands cannot be inspected.
func toolBusy(patterns []string) bool {
	out, err := psCommands()
	if err != nil {
		return true
	}
	return commandBusy(string(out), patterns, runtime.GOOS == "windows")
}

// commandBusy reports whether any process line runs a pattern's command. On
// Windows separators and case are normalized first.
func commandBusy(out string, patterns []string, windows bool) bool {
	if windows {
		out = strings.ToLower(strings.ReplaceAll(out, `\`, "/"))
	}
	for _, line := range strings.Split(out, "\n") {
		if commandLineMatches(line+"\n", patterns) {
			return true
		}
	}
	return false
}

// commandLineMatches reports whether one process line, ending in "\n",
// holds a pattern. "/name " and "/name\n" match a path's last part followed
// by arguments or the line's end, and the pattern without its leading slash
// also matches the line's first word, as ps shows a command typed in a shell.
func commandLineMatches(line string, patterns []string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool {
		return strings.Contains(line, p) || strings.HasPrefix(line, strings.TrimLeft(p, "/"))
	})
}

// runTool bounds an official command and kills its process group on cancellation.
func runTool(ctx context.Context, tool string, args []string, timeout time.Duration) (string, error) {
	return runToolWith(ctx, tool, args, timeout, runToolCmd)
}

// runToolWith is runTool with run starting the command and waiting for it.
func runToolWith(ctx context.Context, tool string, args []string, timeout time.Duration, run func(*exec.Cmd) ([]byte, error)) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := quietCommand(exec.CommandContext(ctx, tool, args...))
	cmd.Env = append(os.Environ(), toolPath(tool))
	if filepath.Base(tool) == "brew" {
		cmd.Env = append(cmd.Env, "HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_ANALYTICS=1", "HOMEBREW_NO_ENV_HINTS=1", "HOMEBREW_NO_INSTALL_CLEANUP=1")
	}
	out, err := run(cmd)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return string(out), err
}

// brewFreedPattern matches Homebrew's estimate and actual release messages.
var brewFreedPattern = regexp.MustCompile(`(?:would free|has freed) approximately ([\d.]+)\s?(B|KB|MB|GB|TB)`)

// parseBrewFreed reads Homebrew's binary-unit disk space report.
func parseBrewFreed(out string) int64 {
	match := brewFreedPattern.FindStringSubmatch(out)
	if len(match) != 3 {
		return 0
	}
	n, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return 0
	}
	power := slices.Index([]string{"B", "KB", "MB", "GB", "TB"}, match[2])
	return int64(n * float64(int64(1)<<(10*power)))
}

// parseSimctlUnavailable returns unique device folders in deterministic order.
func parseSimctlUnavailable(out []byte) []string {
	var list struct {
		Devices map[string][]struct {
			DataPath  string `json:"dataPath"`
			Available bool   `json:"isAvailable"`
		} `json:"devices"`
	}
	if json.Unmarshal(out, &list) != nil {
		return nil
	}
	var roots []string
	for _, devices := range list.Devices {
		for _, device := range devices {
			if !device.Available && filepath.IsAbs(device.DataPath) && filepath.Base(device.DataPath) == "data" {
				roots = append(roots, filepath.Dir(device.DataPath))
			}
		}
	}
	slices.Sort(roots)
	return slices.Compact(roots)
}

// parseSimctlUnusedRuntimes sums SizeBytes for deletable Xcode simulator runtimes
// whose lastUsedAt is strictly before cutoff.
func parseSimctlUnusedRuntimes(out []byte, cutoff time.Time) (int64, bool) {
	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" || trimmed == "{}" {
		return 0, true
	}
	var runtimes map[string]struct {
		Deletable  bool   `json:"deletable"`
		SizeBytes  int64  `json:"sizeBytes"`
		LastUsedAt string `json:"lastUsedAt"`
	}
	if json.Unmarshal(out, &runtimes) != nil {
		return 0, false
	}
	var total int64
	for _, rt := range runtimes {
		if !rt.Deletable || rt.SizeBytes <= 0 || rt.LastUsedAt == "" {
			continue
		}
		usedAt, err := time.Parse(time.RFC3339Nano, rt.LastUsedAt)
		if err != nil {
			continue
		}
		if usedAt.Before(cutoff) {
			total += rt.SizeBytes
		}
	}
	return total, true
}

// containerDFRow matches a row emitted by `docker system df --format json` or `podman system df --format json`.
type containerDFRow struct {
	Type           string `json:"Type"`
	Reclaimable    string `json:"Reclaimable"`
	RawReclaimable *int64 `json:"RawReclaimable"`
}

// parseContainerDFReclaimable extracts the reclaimable byte count for rowType
// from either a JSON array (Podman / newer Docker) or NDJSON lines.
func parseContainerDFReclaimable(out, rowType string) (int64, error) {
	trimmed := strings.TrimSpace(out)
	if trimmed == "" {
		return 0, nil
	}
	var rows []containerDFRow
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal([]byte(trimmed), &rows); err != nil {
			return 0, err
		}
	} else {
		for _, line := range strings.Split(trimmed, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var row containerDFRow
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				return 0, err
			}
			rows = append(rows, row)
		}
	}
	for _, row := range rows {
		if strings.EqualFold(row.Type, rowType) {
			if row.RawReclaimable != nil {
				return max(0, *row.RawReclaimable), nil
			}
			return parseHumanBytes(row.Reclaimable), nil
		}
	}
	return 0, nil
}

// estimateContainerDF queries `docker`/`podman system df` and hides the row cleanly if the daemon is stopped.
func estimateContainerDF(env junkEnv, tool, rowType string) (int64, error) {
	args := []string{"system", "df", "--format", "json"}
	if strings.Contains(strings.ToLower(filepath.Base(tool)), "docker") {
		args = []string{"system", "df", "--format", "{{json .}}"}
	}
	out, err := runTool(env.toolContext(), tool, args, time.Minute)
	if err != nil {
		if isContainerDaemonDown(out) {
			return 0, errBlocked
		}
		return 0, estimateError(out, err)
	}
	n, parseErr := parseContainerDFReclaimable(out, rowType)
	if parseErr != nil {
		return 0, estimateError(out, parseErr)
	}
	return n, nil
}

// estimateDanglingImages sums `Size` across dangling (<none>) images reported by docker/podman.
func estimateDanglingImages(env junkEnv, tool string) (int64, error) {
	out, err := runTool(env.toolContext(), tool, []string{"images", "--filter", "dangling=true", "--format", "{{.Size}}"}, time.Minute)
	if err != nil {
		if isContainerDaemonDown(out) {
			return 0, errBlocked
		}
		return 0, estimateError(out, err)
	}
	return parseImageSizes(out), nil
}

// isContainerDaemonDown reports whether a failed container CLI output merely
// indicates the local daemon / VM is stopped.
func isContainerDaemonDown(out string) bool {
	lower := strings.ToLower(out)
	for _, msg := range []string{
		"cannot connect to the docker daemon",
		"is the docker daemon running",
		"failed to connect to the docker api",
		"cannot connect to podman",
		"unable to connect to podman",
		"dockerdesktoplinuxengine",
		"podman machine",
		"connection refused",
		"no such file or directory",
		"the system cannot find the file specified",
	} {
		if strings.Contains(lower, msg) {
			return true
		}
	}
	return false
}

var (
	humanBytePattern       = regexp.MustCompile(`(?i)^\s*([\d.]+)\s*([kmgt]?i?b)\b`)
	dockerReclaimedPattern = regexp.MustCompile(`(?i)Total reclaimed space:\s*([^\r\n]+)`)
)

// parseHumanBytes parses sizes like "3.42GB (100%)", "128MiB", "45.6 kB", or "0B".
func parseHumanBytes(s string) int64 {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '('); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	m := humanBytePattern.FindStringSubmatch(s)
	if len(m) != 3 {
		return 0
	}
	val, err := strconv.ParseFloat(m[1], 64)
	if err != nil || val <= 0 {
		return 0
	}
	var mult float64
	switch strings.ToLower(m[2]) {
	case "b":
		mult = 1
	case "kb":
		mult = 1e3
	case "kib":
		mult = float64(int64(1) << 10)
	case "mb":
		mult = 1e6
	case "mib":
		mult = float64(int64(1) << 20)
	case "gb":
		mult = 1e9
	case "gib":
		mult = float64(int64(1) << 30)
	case "tb":
		mult = 1e12
	case "tib":
		mult = float64(int64(1) << 40)
	default:
		return 0
	}
	return int64(val * mult)
}

// parseDockerReclaimed extracts "Total reclaimed space: ..." from docker/podman prune output.
func parseDockerReclaimed(out string) (int64, bool) {
	m := dockerReclaimedPattern.FindStringSubmatch(out)
	if len(m) != 2 {
		return 0, false
	}
	return parseHumanBytes(m[1]), true
}

// parseImageSizes sums human-readable sizes emitted line by line.
func parseImageSizes(out string) int64 {
	var total int64
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) != "" {
			total += parseHumanBytes(line)
		}
	}
	return total
}

// toolContext uses the current pass's cancellation for command estimates.
func (env junkEnv) toolContext() context.Context {
	if env.ctx != nil {
		return env.ctx
	}
	return context.Background()
}

// estimateToolFolder queries and measures a tool-owned directory under home.
func estimateToolFolder(env junkEnv, tool string, args []string, timeout time.Duration) (int64, []string, error) {
	out, err := runEstimate(env.toolContext(), tool, args, timeout)
	if err != nil {
		return 0, nil, err
	}
	root := strings.TrimSpace(out)
	if !filepath.IsAbs(root) {
		return 0, nil, errBlocked
	}
	roots := []string{filepath.Clean(root)}
	size, err := env.toolRootsSize(roots)
	return size, roots, err
}

// validToolRoot checks a home target before resolving or measuring its contents.
func (env junkEnv) validToolRoot(root string) bool {
	return filepath.IsAbs(root) && !env.traversalBlocked(root) && within(canonical(root), canonical(env.home)) && env.removable(resolvePath(root), false)
}

// toolRootsSize validates roots and measures without following links or
// ignoring cancellation. It counts what removing the roots gives back:
// blocks that APFS clones share count once, and only when every file
// sharing them is under the roots (see reclaimTally).
func (env junkEnv) toolRootsSize(roots []string) (int64, error) {
	var tally reclaimTally
	for _, root := range roots {
		if !env.validToolRoot(root) {
			return 0, errBlocked
		}
		info, err := os.Lstat(root)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return 0, err
		}
		if !info.Mode().IsRegular() && !info.IsDir() || removalRefused(root, info) {
			return 0, errBlocked
		}
		for _, pattern := range protectedPatterns {
			for _, protected := range env.globTargets(pattern) {
				if within(canonical(protected), canonical(root)) {
					return 0, errBlocked
				}
			}
		}
		err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if env.toolContext().Err() != nil {
				return env.toolContext().Err()
			}
			if errors.Is(err, fs.ErrNotExist) && path == root {
				return nil
			}
			if err != nil {
				return err
			}
			if !entry.Type().IsRegular() {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if info.Mode().IsRegular() {
				tally.add(path, info)
			}
			return nil
		})
		if err != nil {
			return 0, err
		}
	}
	return tally.size, nil
}

// commandOwners includes the Simulator app for simulator cleanup.
func commandOwners(rule *Rule) []string {
	if rule.ID == "review.simulators" {
		return []string{"com.apple.iphonesimulator"}
	}
	return rule.Owners
}

// estimateCommand applies the command's timeout to its read-only estimate.
func estimateCommand(env junkEnv, command *toolCommand, tool string) (int64, bool, []string, error) {
	ctx, cancel := context.WithTimeout(env.toolContext(), command.Timeout)
	defer cancel()
	env.ctx = ctx
	return command.Estimate(env, tool)
}

// expandCommand builds a pending command row when its tool exists.
func expandCommand(env junkEnv, rule *Rule) itemSpec {
	spec := itemSpec{rule: rule, item: JunkItem{ID: rule.ID, Group: string(rule.Group), Default: rule.Default, Trash: rule.Trash, Running: env.running(commandOwners(rule)), Recovery: string(recoveryOf(rule.ID))}}
	if env.findTool(rule.Command.Tool) != "" {
		spec.item.Size = -1
	}
	return spec
}

// cleanTool runs one cleanup, reporting its failure or actual release.
func cleanTool(ctx context.Context, rule *Rule, env junkEnv, hooks cleanHooks, cleaned *int64) CleanResult {
	res := CleanResult{Name: rule.ID}
	command := rule.Command
	tool := env.findTool(command.Tool)
	if tool == "" {
		res.Skipped = "no-tool"
		return res
	}
	if env.guard.failed || toolBusy(command.Busy) {
		res.Skipped = "busy"
		return res
	}
	before, _, roots, err := estimateCommand(env, command, tool)
	if err == nil && env.commandClaims[rule.ID].overlaps(roots) {
		err = errBlocked
	}
	// The clean left the installer folders unwalked, so it does not know the
	// installers in them: a command reaching into one is refused, as it is
	// when the walk finds an installer there.
	if err == nil && len(env.unwalked) > 0 {
		keys := make([]string, len(roots))
		for i, root := range roots {
			keys[i] = canonical(root)
		}
		if reachesInto(itemSpec{roots: keys}, env.unwalked) {
			err = errBlocked
		}
	}
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if err == nil {
		if hooks.checking != nil {
			hooks.checking(rule.ID, tool)
		}
		// Estimation may take minutes; check usage again before the destructive command.
		if env.refreshGuard != nil {
			env.guard = env.refreshGuard()
		}
		if env.running(commandOwners(rule)) {
			res.Skipped = "running"
			return res
		}
		if env.guard.failed || toolBusy(command.Busy) {
			res.Skipped = "busy"
			return res
		}
		for _, root := range roots {
			if env.guard.inUse(resolvePath(root)) {
				res.Skipped = "busy"
				return res
			}
		}
	}
	var out string
	if err == nil {
		out, err = runTool(ctx, tool, command.Args, command.Timeout)
	}
	if err != nil {
		res.Skipped = "failed"
		if errors.Is(err, context.DeadlineExceeded) {
			res.Skipped = "timeout"
		} else if !errors.Is(err, context.Canceled) {
			line := toolOutputLine(out)
			if line == "" {
				line = err.Error()
			}
			res.Failed = []string{line}
		}
		return res
	}
	if command.Freed != nil {
		res.Freed = command.Freed(env, tool, before, out)
	} else {
		after, err := env.toolRootsSize(roots)
		if err != nil {
			res.Skipped, res.Failed = "failed", []string{err.Error()}
			return res
		}
		res.Freed = max(0, before-after)
	}
	*cleaned += res.Freed
	if hooks.removed != nil {
		hooks.removed(rule.ID, tool, *cleaned)
	}
	return res
}
