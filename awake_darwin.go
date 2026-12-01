//go:build darwin

package main

import "errors"

func awakeSupported() bool { return true }

func awakeAcquireNative(reason string) (uint32, error) {
	id, ok := pmCreatePreventSleep(reason)
	if !ok {
		return 0, errors.New("failed to create power assertion")
	}
	return id, nil
}

func awakeReleaseNative(id uint32) {
	pmReleaseAssertion(id)
}
