//go:build darwin

package main

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestCollectSystemDataAvoidsDoubleCountAndSorts(t *testing.T) {
	home := "/Users/demo"
	sizes := map[string]int64{
		filepath.Join(home, "Library", "Containers", "com.docker.docker", "Data", "vms"): 12 * gb,
		filepath.Join(home, "OrbStack", "data"):                                          4 * gb,
		filepath.Join(home, "Library", "Developer", "Xcode", "DerivedData"):              8 * gb,
		filepath.Join(home, "Library", "Caches"):                                         5 * gb,
		filepath.Join(home, "Library", "Logs"):                                           1 * gb,
		filepath.Join(home, "Library", "Application Support"):                            6 * gb,
		// Total ~/Library/Containers includes the 12 GB Docker VM dir plus 3 GB other containers.
		filepath.Join(home, "Library", "Containers"): 15 * gb,
		filepath.Join(home, ".claude"):               2 * gb,
	}

	probe := systemDataProbe{
		home: func() string { return home },
		dirSize: func(_ context.Context, path string) int64 {
			return sizes[path]
		},
		swapBytes: func() int64 { return 2 * gb },
		snapshots: func(context.Context) int { return 3 },
		aiPaths:   func() []string { return []string{filepath.Join(home, ".claude")} },
		now:       func() time.Time { return time.Unix(1700000000, 0) },
	}

	sum := collectSystemData(context.Background(), probe)
	if !sum.Supported || sum.At != 1700000000 {
		t.Fatalf("summary header = %+v", sum)
	}
	// Containers = 12+4 = 16GB
	// appData = 6 + (15-12) = 9GB
	// xcode = 8GB
	// caches = 5+1 = 6GB
	// ai = 2GB
	// swap = 2GB (tie with ai -> sorted alphabetically "ai" < "swap")
	// snapshots = count 3, bytes 0
	wantOrder := []string{"containers", "appData", "xcode", "caches", "ai", "swap", "snapshots"}
	var gotOrder []string
	for _, b := range sum.Buckets {
		gotOrder = append(gotOrder, b.ID)
	}
	if !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("order = %v, want %v (buckets=%+v)", gotOrder, wantOrder, sum.Buckets)
	}
	wantTotal := int64(16+9+8+6+2+2) * gb
	if sum.Total != wantTotal {
		t.Fatalf("total = %d, want %d", sum.Total, wantTotal)
	}
	if sum.Buckets[6].Count != 3 || sum.Buckets[6].Bytes != 0 {
		t.Fatalf("snapshots bucket = %+v", sum.Buckets[6])
	}
	if sum.Buckets[0].Action != "clean" || sum.Buckets[1].Action != "process-disk" || sum.Buckets[5].Action != "process-mem" {
		t.Fatalf("actions unexpected: %+v", sum.Buckets)
	}
}
