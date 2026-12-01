//go:build windows

package main

import "testing"

func TestWindowsAwakeLifecycle(t *testing.T) {
	st := (Cleaner{}).Awake()
	if !st.Supported || st.Active {
		t.Fatalf("initial awake state = %+v", st)
	}
	st, err := (Cleaner{}).SetAwake(true, 1)
	if err != nil || !st.Supported || !st.Active || st.Until == 0 {
		t.Fatalf("SetAwake(true, 1) = %+v, %v", st, err)
	}
	st, err = (Cleaner{}).SetAwake(false, 0)
	if err != nil || st.Active || st.Until != 0 {
		t.Fatalf("SetAwake(false, 0) = %+v, %v", st, err)
	}
}
