package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

type cliStatusPayload struct {
	Version string       `json:"version"`
	OS      string       `json:"os"`
	Arch    string       `json:"arch"`
	Disk    DiskStat     `json:"disk"`
	Sample  StatusSample `json:"sample"`
	Awake   AwakeState   `json:"awake"`
	At      int64        `json:"at"`
}

type cliJunkRow struct {
	ID       string   `json:"id"`
	Group    string   `json:"group,omitempty"`
	Name     string   `json:"name"`
	Size     int64    `json:"size"`
	Default  bool     `json:"default"`
	Trash    bool     `json:"trash,omitempty"`
	Running  bool     `json:"running,omitempty"`
	Denied   bool     `json:"denied,omitempty"`
	Recovery string   `json:"recovery,omitempty"`
	Problem  string   `json:"problem,omitempty"`
	Paths    []string `json:"paths,omitempty"`
}

type cliJunkPayload struct {
	SafeOnly   bool         `json:"safeOnly"`
	TotalBytes int64        `json:"totalBytes"`
	SafeBytes  int64        `json:"safeBytes"`
	Items      []cliJunkRow `json:"items"`
	At         int64        `json:"at"`
}

type cliAIPayload struct {
	Tools      []AITool        `json:"tools"`
	TotalBytes int64           `json:"totalBytes"`
	Models     *AIModelsResult `json:"models,omitempty"`
	At         int64           `json:"at"`
}

type cliCleanPayload struct {
	DryRun       bool           `json:"dryRun"`
	SafeOnly     bool           `json:"safeOnly"`
	PlannedBytes int64          `json:"plannedBytes"`
	FreedBytes   int64          `json:"freedBytes"`
	Rows         []SafeSpaceRow `json:"rows"`
	Results      []CleanResult  `json:"results"`
	At           int64          `json:"at"`
}

type cliDeps struct {
	version   func() string
	status    func(ctx context.Context) (cliStatusPayload, error)
	scanJunk  func(ctx context.Context, safeOnly bool) (cliJunkPayload, error)
	scanAI    func(ctx context.Context, toolID string, includeModels bool) (cliAIPayload, error)
	aiRunning func(ctx context.Context) (ClaudeRunning, error)
	cleanSafe func(ctx context.Context, ids []string, dryRun bool, source string) (cliCleanPayload, error)
}

var errCLIStatusDone = errors.New("status sample captured")

func cliAppVersion() string {
	if v := strings.TrimSpace(mygo.App.Version()); v != "" {
		return v
	}
	return "dev"
}

func defaultCLIDeps() cliDeps {
	return cliDeps{
		version: cliAppVersion,
		status: func(ctx context.Context) (cliStatusPayload, error) {
			disk := (Cleaner{}).Disk()
			var sample StatusSample
			sampleCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			err := watchStatusWith(sampleCtx, func(s StatusSample) error {
				sample = s
				cancel()
				return errCLIStatusDone
			}, realStatusSource())
			if err != nil && !errors.Is(err, errCLIStatusDone) && !errors.Is(err, context.Canceled) {
				if sample.Memory.Total == 0 {
					sample.Memory = realStatusSource().memory()
				}
			}
			return cliStatusPayload{
				Version: cliAppVersion(),
				OS:      runtime.GOOS,
				Arch:    runtime.GOARCH,
				Disk:    disk,
				Sample:  sample,
				Awake:   (Cleaner{}).Awake(),
				At:      time.Now().Unix(),
			}, nil
		},
		scanJunk: func(ctx context.Context, safeOnly bool) (cliJunkPayload, error) {
			env := currentJunkEnv()
			if safeOnly {
				space := measureSafeSpace(ctx, env)
				rows := make([]cliJunkRow, 0, len(space.Rows))
				for _, r := range space.Rows {
					rows = append(rows, cliJunkRow{
						ID:       r.ID,
						Name:     r.Name,
						Size:     r.Size,
						Default:  true,
						Recovery: r.Recovery,
					})
				}
				return cliJunkPayload{
					SafeOnly:   true,
					TotalBytes: space.Bytes,
					SafeBytes:  space.Bytes,
					Items:      rows,
					At:         time.Now().Unix(),
				}, ctx.Err()
			}
			env.ctx = ctx
			env.observe = true
			specs, summary := expandItems(&env)
			items, _ := measureJunk(ctx, specs, env, summary, nil, nil)
			rows := make([]cliJunkRow, 0, len(items))
			var total, safeTotal int64
			for _, it := range items {
				if it.Size <= 0 && it.Problem == "" {
					continue
				}
				total += it.Size
				if it.Default && !it.Trash && !it.Running && !it.Denied && it.Problem == "" {
					safeTotal += it.Size
				}
				rows = append(rows, cliJunkRow{
					ID:       it.ID,
					Group:    it.Group,
					Name:     it.Name,
					Size:     it.Size,
					Default:  it.Default,
					Trash:    it.Trash,
					Running:  it.Running,
					Denied:   it.Denied,
					Recovery: it.Recovery,
					Problem:  it.Problem,
					Paths:    it.Paths,
				})
			}
			slices.SortStableFunc(rows, func(a, b cliJunkRow) int {
				return cmp.Or(cmp.Compare(b.Size, a.Size), strings.Compare(a.ID, b.ID))
			})
			return cliJunkPayload{
				SafeOnly:   false,
				TotalBytes: total,
				SafeBytes:  safeTotal,
				Items:      rows,
				At:         time.Now().Unix(),
			}, ctx.Err()
		},
		scanAI: func(ctx context.Context, toolID string, includeModels bool) (cliAIPayload, error) {
			var (
				res AIScanResult
				err error
			)
			if strings.TrimSpace(toolID) != "" {
				res, err = (Cleaner{}).ScanAITool(ctx, strings.TrimSpace(toolID))
			} else {
				res, err = (Cleaner{}).ScanAITools(ctx)
			}
			if err != nil {
				return cliAIPayload{}, err
			}
			var total int64
			for _, tool := range res.Tools {
				total += tool.Size
			}
			out := cliAIPayload{
				Tools:      res.Tools,
				TotalBytes: total,
				At:         time.Now().Unix(),
			}
			if includeModels {
				models, merr := (Cleaner{}).ScanAIModels(ctx)
				if merr != nil {
					return cliAIPayload{}, merr
				}
				out.Models = &models
				for _, src := range models.Sources {
					out.TotalBytes += src.Size
				}
			}
			return out, nil
		},
		aiRunning: func(ctx context.Context) (ClaudeRunning, error) {
			return (Cleaner{}).ClaudeRunning(ctx)
		},
		cleanSafe: func(ctx context.Context, ids []string, dryRun bool, source string) (cliCleanPayload, error) {
			env := currentJunkEnv()
			space := measureSafeSpace(ctx, env)
			if err := ctx.Err(); err != nil {
				return cliCleanPayload{}, err
			}
			wanted := map[string]bool{}
			for _, id := range ids {
				if trimmed := strings.TrimSpace(id); trimmed != "" {
					wanted[trimmed] = true
				}
			}
			var matched []SafeSpaceRow
			var matchedIDs []string
			var planned int64
			for _, row := range space.Rows {
				if len(wanted) > 0 && !wanted[row.ID] {
					continue
				}
				matched = append(matched, row)
				matchedIDs = append(matchedIDs, row.ID)
				planned += row.Size
			}
			if matched == nil {
				matched = []SafeSpaceRow{}
			}
			out := cliCleanPayload{
				DryRun:       dryRun,
				SafeOnly:     true,
				PlannedBytes: planned,
				Rows:         matched,
				Results:      []CleanResult{},
				At:           time.Now().Unix(),
			}
			if dryRun || len(matchedIDs) == 0 {
				return out, nil
			}
			env.refreshGuard = probeUsage
			results := cleanSafeSpaceWithSource(ctx, env, matchedIDs, time.UnixMilli(space.At), cleanHooks{}, source)
			if results == nil {
				results = []CleanResult{}
			}
			var freed int64
			for _, r := range results {
				freed += r.Freed + r.Trashed
			}
			out.Results = results
			out.FreedBytes = freed
			return out, ctx.Err()
		},
	}
}

// runCLI intercepts explicit headless CLI subcommands before GUI startup.
// Unrecognized flags (such as macOS Finder's -psn_0_xxx) and empty args return
// handled=false so normal GUI startup proceeds untouched.
func runCLI(args []string, stdin io.Reader, stdout, stderr io.Writer) (int, bool) {
	return runCLIWith(args, stdin, stdout, stderr, defaultCLIDeps())
}

func runCLIWith(args []string, stdin io.Reader, stdout, stderr io.Writer, deps cliDeps) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	cmd := args[0]
	switch cmd {
	case "version", "-v", "--version":
		fmt.Fprintln(stdout, deps.version())
		return 0, true
	case "help", "-h", "--help":
		printCLIUsage(stdout)
		return 0, true
	case "status":
		return runCLIStatus(args[1:], stdout, stderr, deps), true
	case "scan":
		return runCLIScan(args[1:], stdout, stderr, deps), true
	case "ai":
		return runCLIAI(args[1:], stdout, stderr, deps), true
	case "clean":
		return runCLIClean(args[1:], stdout, stderr, deps), true
	case "mcp":
		if len(args) > 1 {
			fmt.Fprintln(stderr, "usage: cleanzo mcp")
			return 2, true
		}
		if err := serveMCP(context.Background(), stdin, stdout, deps); err != nil {
			fmt.Fprintf(stderr, "mcp error: %v\n", err)
			return 1, true
		}
		return 0, true
	default:
		return 0, false
	}
}

func printCLIUsage(w io.Writer) {
	fmt.Fprint(w, `Cleanzo CLI & MCP Server

Usage:
  cleanzo status [--json]
  cleanzo scan [--safe-only] [--json]
  cleanzo ai scan [--tool <id>] [--models] [--json]
  cleanzo ai running [--json]
  cleanzo clean [--safe] [--dry-run] [--yes] [--id <id>...] [--json]
  cleanzo mcp
  cleanzo version

Safety:
  "cleanzo clean" defaults to dry-run. Actual cleanup deletes ONLY SafeSpace
  default-safe caches/logs and requires both --safe and --yes.
`)
}

func cliWriteJSON(w io.Writer, v any) int {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return 1
	}
	return 0
}

func runCLIStatus(args []string, stdout, stderr io.Writer, deps cliDeps) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(stderr, "unexpected arguments:", strings.Join(fs.Args(), " "))
		return 2
	}
	st, err := deps.status(context.Background())
	if err != nil {
		fmt.Fprintf(stderr, "status error: %v\n", err)
		return 1
	}
	if *asJSON {
		return cliWriteJSON(stdout, st)
	}
	fmt.Fprintf(stdout, "Cleanzo %s (%s/%s)\n", st.Version, st.OS, st.Arch) // slash-ok: platform os/arch display
	fmt.Fprintf(stdout, "Disk:   %s free of %s (%s used)\n",
		cliHumanBytes(st.Disk.Free), cliHumanBytes(st.Disk.Total), cliHumanBytes(st.Disk.Used))
	if st.Sample.Memory.Total > 0 {
		fmt.Fprintf(stdout, "Memory: %s used of %s (pressure: %s)\n",
			cliHumanBytes(int64(st.Sample.Memory.Used)), cliHumanBytes(int64(st.Sample.Memory.Total)), cliPressureLabel(st.Sample.Memory.Pressure))
	}
	fmt.Fprintf(stdout, "CPU:    %.1f%%\n", st.Sample.CPU.Usage)
	if st.Awake.Supported {
		state := "off"
		if st.Awake.Active {
			if st.Awake.Until > 0 {
				state = "on until " + time.Unix(st.Awake.Until, 0).Format("15:04")
			} else {
				state = "on"
			}
		}
		fmt.Fprintf(stdout, "Awake:  %s\n", state)
	}
	return 0
}

func runCLIScan(args []string, stdout, stderr io.Writer, deps cliDeps) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	safeOnly := fs.Bool("safe-only", false, "scan only default-safe items")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(stderr, "unexpected arguments:", strings.Join(fs.Args(), " "))
		return 2
	}
	res, err := deps.scanJunk(context.Background(), *safeOnly)
	if err != nil {
		fmt.Fprintf(stderr, "scan error: %v\n", err)
		return 1
	}
	if *asJSON {
		return cliWriteJSON(stdout, res)
	}
	fmt.Fprintf(stdout, "Found %d items totaling %s (safe: %s)\n",
		len(res.Items), cliHumanBytes(res.TotalBytes), cliHumanBytes(res.SafeBytes))
	for _, it := range res.Items {
		tag := "optional"
		if it.Default && !it.Trash {
			tag = "safe"
		}
		if it.Running {
			tag = "running"
		}
		name := it.Name
		if name == "" {
			name = it.ID
		}
		fmt.Fprintf(stdout, "  %-28s %-10s %10s  %s\n", it.ID, tag, cliHumanBytes(it.Size), name)
	}
	return 0
}

func runCLIAI(args []string, stdout, stderr io.Writer, deps cliDeps) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: cleanzo ai <scan|running> [flags]")
		return 2
	}
	switch args[0] {
	case "scan":
		fs := flag.NewFlagSet("ai scan", flag.ContinueOnError)
		fs.SetOutput(stderr)
		toolID := fs.String("tool", "", "filter to a single AI tool ID")
		models := fs.Bool("models", false, "include local AI models scan")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		res, err := deps.scanAI(context.Background(), *toolID, *models)
		if err != nil {
			fmt.Fprintf(stderr, "ai scan error: %v\n", err)
			return 1
		}
		if *asJSON {
			return cliWriteJSON(stdout, res)
		}
		fmt.Fprintf(stdout, "AI total: %s\n", cliHumanBytes(res.TotalBytes))
		for _, tool := range res.Tools {
			if !tool.Installed && tool.Size == 0 {
				continue
			}
			state := ""
			if tool.Running {
				state = " [running]"
			}
			fmt.Fprintf(stdout, "  %-14s %10s%s\n", tool.ID, cliHumanBytes(tool.Size), state)
		}
		if res.Models != nil {
			var modelsTotal int64
			for _, src := range res.Models.Sources {
				modelsTotal += src.Size
			}
			if modelsTotal > 0 {
				fmt.Fprintf(stdout, "Models: %s\n", cliHumanBytes(modelsTotal))
				for _, src := range res.Models.Sources {
					for _, m := range src.Models {
						fmt.Fprintf(stdout, "  %-14s %10s  %s\n", src.ID, cliHumanBytes(m.Size), m.Name)
					}
				}
			}
		}
		return 0
	case "running":
		fs := flag.NewFlagSet("ai running", flag.ContinueOnError)
		fs.SetOutput(stderr)
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		res, err := deps.aiRunning(context.Background())
		if err != nil {
			fmt.Fprintf(stderr, "ai running error: %v\n", err)
			return 1
		}
		if *asJSON {
			return cliWriteJSON(stdout, res)
		}
		fmt.Fprintf(stdout, "Open sessions: %d, Orphaned groups: %d\n", len(res.Sessions), len(res.Left))
		for _, s := range res.Sessions {
			fmt.Fprintf(stdout, "  [session %d] %s (%s) %s\n", s.Pid, s.Project, s.Status, cliHumanBytes(int64(s.Memory)))
			for _, c := range s.Commands {
				mcpTag := ""
				if c.MCP {
					mcpTag = " [MCP]"
				}
				fmt.Fprintf(stdout, "    - pid %d %s%s (%s)\n", c.Pid, c.Command, mcpTag, cliHumanBytes(int64(c.Memory)))
			}
		}
		for _, l := range res.Left {
			fmt.Fprintf(stdout, "  [left %s] %s\n", l.ID, l.Project)
			for _, p := range l.Procs {
				mcpTag := ""
				if p.MCP {
					mcpTag = " [MCP]"
				}
				fmt.Fprintf(stdout, "    - pid %d %s%s (%s)\n", p.Pid, p.Command, mcpTag, cliHumanBytes(int64(p.Memory)))
			}
		}
		return 0
	default:
		fmt.Fprintf(stderr, "unknown ai subcommand %q (expected scan or running)\n", args[0])
		return 2
	}
}

type cliStringSlice []string

func (s *cliStringSlice) String() string { return strings.Join(*s, ",") }
func (s *cliStringSlice) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			*s = append(*s, trimmed)
		}
	}
	return nil
}

func runCLIClean(args []string, stdout, stderr io.Writer, deps cliDeps) int {
	fs := flag.NewFlagSet("clean", flag.ContinueOnError)
	fs.SetOutput(stderr)
	safe := fs.Bool("safe", false, "confirm SafeSpace-only cleanup scope")
	dryRunFlag := fs.Bool("dry-run", false, "preview SafeSpace cleanup without deleting files")
	yes := fs.Bool("yes", false, "execute SafeSpace cleanup (requires --safe and no --dry-run)")
	asJSON := fs.Bool("json", false, "output JSON")
	var ids cliStringSlice
	fs.Var(&ids, "id", "restrict cleanup to specific SafeSpace ID(s)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(stderr, "unexpected arguments:", strings.Join(fs.Args(), " "))
		return 2
	}
	if *yes && !*safe {
		fmt.Fprintln(stderr, "refusing to delete without --safe: CLI cleanup only supports SafeSpace default-safe caches (cleanzo clean --safe --yes)")
		return 2
	}
	dryRun := *dryRunFlag || !(*safe && *yes)
	res, err := deps.cleanSafe(context.Background(), ids, dryRun, "cli")
	if err != nil {
		fmt.Fprintf(stderr, "clean error: %v\n", err)
		return 1
	}
	if *asJSON {
		return cliWriteJSON(stdout, res)
	}
	if res.DryRun {
		fmt.Fprintf(stdout, "Dry run (no files deleted): %d SafeSpace items, %s reclaimable\n",
			len(res.Rows), cliHumanBytes(res.PlannedBytes))
		for _, r := range res.Rows {
			fmt.Fprintf(stdout, "  %-28s %10s  %s\n", r.ID, cliHumanBytes(r.Size), r.Name)
		}
		return 0
	}
	fmt.Fprintf(stdout, "Cleaned %d SafeSpace items, freed %s\n", len(res.Results), cliHumanBytes(res.FreedBytes))
	for _, r := range res.Results {
		fmt.Fprintf(stdout, "  %-28s %10s\n", r.Name, cliHumanBytes(r.Freed+r.Trashed))
	}
	return 0
}

func cliHumanBytes(b int64) string {
	if b < 0 {
		return fmt.Sprintf("%d B", b)
	}
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}
	units := []string{"KB", "MB", "GB", "TB", "PB"}
	return fmt.Sprintf("%.1f %s", float64(b)/float64(div), units[exp])
}

func cliPressureLabel(p uint64) string {
	switch p {
	case 4:
		return "critical"
	case 2:
		return "warn"
	default:
		return "normal"
	}
}
