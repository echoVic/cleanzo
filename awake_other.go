//go:build !darwin && !windows

package main

func awakeSupported() bool { return false }

func awakeAcquireNative(string) (uint32, error) {
	return 0, codeError{Code: "unsupported"}
}

func awakeReleaseNative(uint32) {}
