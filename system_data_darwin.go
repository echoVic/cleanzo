//go:build darwin

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type systemDataProbe struct {
	home      func() string
	dirSize   func(context.Context, string) int64
	swapBytes func() int64
	snapshots func(context.Context) int
	aiPaths   func() []string
	now       func() time.Time
}

func readSystemDataSummary(ctx context.Context) (SystemDataSummary, error) {
	return collectSystemData(ctx, realSystemDataProbe()), ctx.Err()
}

func realSystemDataProbe() systemDataProbe {
	return systemDataProbe{
		home: homeDir,
		dirSize: func(ctx context.Context, path string) int64 {
			if _, err := os.Lstat(path); err != nil {
				return 0
			}
			n, err := duSize(ctx, path, 15*time.Second)
			if err != nil || n < 0 {
				return 0
			}
			return n
		},
		swapBytes: func() int64 {
			_, total := readSwapUsage()
			return int64(total)
		},
		snapshots: func(ctx context.Context) int {
			tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			out, err := exec.CommandContext(tctx, "/usr/bin/tmutil", "listlocalsnapshots", "/").Output()
			if err != nil {
				return 0
			}
			return parseLocalSnapshots(string(out))
		},
		aiPaths: systemDataAIRoots,
		now:     time.Now,
	}
}

// systemDataAIRoots returns unique AI tool and model directories that sit
// outside ~/Library/Caches and ~/Library/Application Support to prevent double counting.
func systemDataAIRoots() []string {
	home := homeDir()
	if home == "" {
		return nil
	}
	caches := canonical(filepath.Join(home, "Library", "Caches"))
	appSupport := canonical(filepath.Join(home, "Library", "Application Support"))
	containers := canonical(filepath.Join(home, "Library", "Containers"))

	var candidates []string
	for _, tool := range aiTools {
		if p := aiRootDir(tool, ""); p != "" {
			candidates = append(candidates, p)
		}
		for _, r := range tool.Roots {
			for _, d := range r.Dirs() {
				if _, err := os.Lstat(d); err == nil {
					candidates = append(candidates, d)
				}
			}
		}
	}
	for _, src := range allAIModelSources() {
		if root := aiModelRoot(src); root != "" {
			if _, err := os.Lstat(root); err == nil {
				candidates = append(candidates, root)
			}
		}
	}

	var out []string
	seen := map[string]bool{}
	for _, p := range candidates {
		c := canonical(p)
		if c == "" || seen[c] {
			continue
		}
		if within(c, caches) || within(c, appSupport) || within(c, containers) {
			continue
		}
		// Skip children when a parent AI directory is already included.
		nested := false
		for _, existing := range out {
			if within(c, canonical(existing)) {
				nested = true
				break
			}
		}
		if nested {
			continue
		}
		seen[c] = true
		out = append(out, p)
	}
	return out
}

func collectSystemData(ctx context.Context, probe systemDataProbe) SystemDataSummary {
	home := probe.home()
	dockerVMs := filepath.Join(home, "Library", "Containers", "com.docker.docker", "Data", "vms")
	containersDir := filepath.Join(home, "Library", "Containers")

	sumPaths := func(paths []string) int64 {
		var total int64
		for _, p := range paths {
			if ctx.Err() != nil {
				return total
			}
			if strings.TrimSpace(p) == "" {
				continue
			}
			total += probe.dirSize(ctx, p)
		}
		return total
	}

	var (
		wg               sync.WaitGroup
		dockerVMsBytes   int64
		otherContainers  int64
		xcodeBytes       int64
		aiBytes          int64
		cachesBytes      int64
		appSupportBytes  int64
		allContainerApps int64
		swapTotal        int64
		snapshotCount    int
	)

	run := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}

	run(func() { dockerVMsBytes = probe.dirSize(ctx, dockerVMs) })
	run(func() {
		otherContainers = sumPaths([]string{
			filepath.Join(home, "OrbStack", "data"),
			filepath.Join(home, ".colima", "_lima"),
			filepath.Join(home, ".local", "share", "containers"),
		})
	})
	run(func() {
		xcodeBytes = sumPaths([]string{
			filepath.Join(home, "Library", "Developer", "Xcode", "DerivedData"),
			filepath.Join(home, "Library", "Developer", "Xcode", "Archives"),
			filepath.Join(home, "Library", "Developer", "CoreSimulator"),
		})
	})
	run(func() {
		if probe.aiPaths != nil {
			aiBytes = sumPaths(probe.aiPaths())
		}
	})
	run(func() {
		cachesBytes = sumPaths([]string{
			filepath.Join(home, "Library", "Caches"),
			filepath.Join(home, "Library", "Logs"),
		})
	})
	run(func() {
		appSupportBytes = probe.dirSize(ctx, filepath.Join(home, "Library", "Application Support"))
	})
	run(func() {
		allContainerApps = probe.dirSize(ctx, containersDir)
	})
	run(func() {
		if probe.swapBytes != nil {
			swapTotal = probe.swapBytes()
		}
	})
	run(func() {
		if probe.snapshots != nil {
			snapshotCount = probe.snapshots(ctx)
		}
	})
	wg.Wait()

	appDataBytes := appSupportBytes + max(0, allContainerApps-dockerVMsBytes)
	containerTotal := dockerVMsBytes + otherContainers

	buckets := sortSystemDataBuckets([]SystemDataBucket{
		{ID: "containers", Bytes: containerTotal, Action: "clean"},
		{ID: "xcode", Bytes: xcodeBytes, Action: "clean"},
		{ID: "ai", Bytes: aiBytes, Action: "aispace"},
		{ID: "caches", Bytes: cachesBytes, Action: "clean"},
		{ID: "appData", Bytes: appDataBytes, Action: "process-disk"},
		{ID: "swap", Bytes: swapTotal, Action: "process-mem"},
		{ID: "snapshots", Count: snapshotCount},
	})

	var total int64
	for _, b := range buckets {
		total += b.Bytes
	}

	return SystemDataSummary{
		Supported: true,
		Total:     total,
		Buckets:   buckets,
		At:        probe.now().Unix(),
	}
}
