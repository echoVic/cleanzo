//go:build !darwin

package main

import (
	"context"
	"time"
)

func readSystemDataSummary(context.Context) (SystemDataSummary, error) {
	return SystemDataSummary{
		Supported: false,
		Buckets:   []SystemDataBucket{},
		At:        time.Now().Unix(),
	}, nil
}
