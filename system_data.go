package main

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"
)

// SystemDataBucket is one measurable contributor to System Data.
type SystemDataBucket struct {
	ID     string `json:"id"`               // "containers", "xcode", "ai", "caches", "appData", "swap", "snapshots"
	Bytes  int64  `json:"bytes"`            // measured bytes on disk (0 for count-only snapshots)
	Count  int    `json:"count,omitempty"`  // local snapshot count
	Action string `json:"action,omitempty"` // "clean", "aispace", "process-disk", "process-mem", or ""
}

// SystemDataSummary breaks down measurable contributors to System Data.
type SystemDataSummary struct {
	Supported bool               `json:"supported"`
	Total     int64              `json:"total"`
	Buckets   []SystemDataBucket `json:"buckets"`
	At        int64              `json:"at"`
}

// SystemDataSummary inspects common controllable System Data contributors (read-only).
func (Cleaner) SystemDataSummary(ctx context.Context) (SystemDataSummary, error) {
	return readSystemDataSummary(ctx)
}

func parseLocalSnapshots(out string) int {
	n := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(strings.TrimSpace(line), "com.apple.TimeMachine.") {
			n++
		}
	}
	return n
}

func sortSystemDataBuckets(buckets []SystemDataBucket) []SystemDataBucket {
	var out []SystemDataBucket
	for _, b := range buckets {
		if b.Bytes <= 0 && b.Count <= 0 {
			continue
		}
		out = append(out, b)
	}
	if out == nil {
		return []SystemDataBucket{}
	}
	slices.SortStableFunc(out, func(a, b SystemDataBucket) int {
		if a.Bytes != b.Bytes {
			return cmp.Compare(b.Bytes, a.Bytes)
		}
		return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.ID, b.ID))
	})
	return out
}

var _ = time.Now
