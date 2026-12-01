//go:build windows

package main

import (
	"errors"
	"runtime"
	"sync"

	"golang.org/x/sys/windows"
)

var (
	awakeKernel32           = windows.NewLazySystemDLL("kernel32.dll")
	setThreadExecutionState = awakeKernel32.NewProc("SetThreadExecutionState")
)

const (
	esContinuous     = 0x80000000
	esSystemRequired = 0x00000001
)

type awakeWinHolder struct {
	stop chan struct{}
	done chan struct{}
}

var (
	awakeWinMu      sync.Mutex
	awakeWinNext    uint32
	awakeWinHolders = map[uint32]awakeWinHolder{}
)

func awakeSupported() bool { return true }

func awakeAcquireNative(string) (uint32, error) {
	stop := make(chan struct{})
	done := make(chan struct{})
	ready := make(chan error, 1)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(done)

		ret, _, callErr := setThreadExecutionState.Call(uintptr(esContinuous | esSystemRequired))
		if ret == 0 {
			if callErr != nil && !errors.Is(callErr, windows.ERROR_SUCCESS) {
				ready <- callErr
			} else {
				ready <- errors.New("SetThreadExecutionState failed")
			}
			return
		}
		ready <- nil
		<-stop
		_, _, _ = setThreadExecutionState.Call(uintptr(esContinuous))
	}()

	if err := <-ready; err != nil {
		return 0, err
	}

	awakeWinMu.Lock()
	awakeWinNext++
	if awakeWinNext == 0 {
		awakeWinNext++
	}
	id := awakeWinNext
	awakeWinHolders[id] = awakeWinHolder{stop: stop, done: done}
	awakeWinMu.Unlock()
	return id, nil
}

func awakeReleaseNative(id uint32) {
	if id == 0 {
		return
	}
	awakeWinMu.Lock()
	h, ok := awakeWinHolders[id]
	if ok {
		delete(awakeWinHolders, id)
	}
	awakeWinMu.Unlock()
	if ok {
		close(h.stop)
		<-h.done
	}
}
