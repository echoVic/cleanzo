package main

import (
	"slices"
	"testing"
	"time"
)

func TestAwakeControllerLifecycle(t *testing.T) {
	nowTime := time.Date(2026, 12, 1, 20, 0, 0, 0, time.Local)
	var acquires, releases []uint32
	var events []AwakeState
	var nextID uint32 = 100

	c := &awakeController{
		supported: func() bool { return true },
		acquire: func(reason string) (uint32, error) {
			nextID++
			acquires = append(acquires, nextID)
			return nextID, nil
		},
		release: func(id uint32) {
			releases = append(releases, id)
		},
		now:       func() time.Time { return nowTime },
		afterFunc: time.AfterFunc,
		onChange: func(st AwakeState) {
			events = append(events, st)
		},
	}

	// Enable with 60m timer
	st, err := c.set(true, 60)
	if err != nil {
		t.Fatalf("set(true, 60): %v", err)
	}
	if !st.Supported || !st.Active || st.Until != nowTime.Add(60*time.Minute).Unix() {
		t.Fatalf("unexpected state: %+v", st)
	}
	if len(acquires) != 1 || len(releases) != 0 {
		t.Fatalf("acquires=%v releases=%v", acquires, releases)
	}

	// Update duration to 120m while already active: reuses assertion, bumps gen
	oldGen := c.gen
	st, err = c.set(true, 120)
	if err != nil {
		t.Fatalf("set(true, 120): %v", err)
	}
	if len(acquires) != 1 || len(releases) != 0 {
		t.Fatalf("should reuse assertion: acquires=%v releases=%v", acquires, releases)
	}
	if st.Until != nowTime.Add(120*time.Minute).Unix() {
		t.Fatalf("until = %d, want %d", st.Until, nowTime.Add(120*time.Minute).Unix())
	}

	// Stale timer generation does nothing
	c.expire(oldGen)
	if !c.state().Active {
		t.Fatal("stale expire turned off active awake state")
	}

	// Current timer generation expires cleanly
	c.expire(c.gen)
	st = c.state()
	if st.Active || st.Until != 0 {
		t.Fatalf("after expire state = %+v", st)
	}
	if !slices.Equal(releases, []uint32{101}) {
		t.Fatalf("releases = %v, want [101]", releases)
	}

	// Double-off is a no-op without firing spurious release or onChange
	eventsBefore := len(events)
	st, err = c.set(false, 0)
	if err != nil || st.Active || len(events) != eventsBefore {
		t.Fatalf("double-off: st=%+v err=%v events=%d->%d", st, err, eventsBefore, len(events))
	}
}

func TestAwakeMenuLabel(t *testing.T) {
	saved := awakeCtrl
	t.Cleanup(func() { awakeCtrl = saved })

	nowTime := time.Date(2026, 12, 1, 20, 15, 0, 0, time.Local)
	awakeCtrl = &awakeController{
		supported: func() bool { return true },
		acquire:   func(string) (uint32, error) { return 42, nil },
		release:   func(uint32) {},
		now:       func() time.Time { return nowTime },
		afterFunc: time.AfterFunc,
	}
	text := func(key string, vars map[string]string) string {
		if tstr := vars["time"]; tstr != "" {
			return key + ":" + tstr
		}
		return key
	}

	if got := awakeMenuLabel(text); got != "menubar.tray.awakeOff" {
		t.Fatalf("off label = %q", got)
	}
	if _, err := awakeCtrl.set(true, 0); err != nil {
		t.Fatal(err)
	}
	if got := awakeMenuLabel(text); got != "menubar.tray.awakeOn" {
		t.Fatalf("indefinite label = %q", got)
	}
	if _, err := awakeCtrl.set(true, 45); err != nil {
		t.Fatal(err)
	}
	wantClock := nowTime.Add(45 * time.Minute).Format("15:04")
	if got := awakeMenuLabel(text); got != "menubar.tray.awakeOnUntil:"+wantClock {
		t.Fatalf("timed label = %q, want %q", got, "menubar.tray.awakeOnUntil:"+wantClock)
	}
	awakeCtrl.stop()
}

func TestAwakeUnsupported(t *testing.T) {
	c := &awakeController{supported: func() bool { return false }}
	st, err := c.set(true, 30)
	ce, ok := err.(codeError)
	if st.Supported || !ok || ce.Code != "unsupported" {
		t.Fatalf("st=%+v err=%v, want unsupported", st, err)
	}
}
