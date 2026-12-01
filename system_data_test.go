package main

import (
	"context"
	"runtime"
	"testing"
)

func TestParseLocalSnapshots(t *testing.T) {
	raw := `Snapshots for disk /:
com.apple.TimeMachine.2026-12-01-081200.local
com.apple.TimeMachine.2026-12-01-091200.local
`
	if got := parseLocalSnapshots(raw); got != 2 {
		t.Fatalf("parseLocalSnapshots = %d, want 2", got)
	}
	if got := parseLocalSnapshots("No snapshots\n"); got != 0 {
		t.Fatalf("empty snapshots = %d, want 0", got)
	}
}

func TestSystemDataUnsupportedOffDarwin(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("non-darwin contract")
	}
	sum, err := (Cleaner{}).SystemDataSummary(context.Background())
	if err != nil || sum.Supported || len(sum.Buckets) != 0 {
		t.Fatalf("off-darwin = %+v, err=%v", sum, err)
	}
}
