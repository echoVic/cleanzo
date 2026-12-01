package main

import (
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// AwakeState reports whether Cleanzo is preventing the system from sleeping.
type AwakeState struct {
	Supported bool  `json:"supported"`
	Active    bool  `json:"active"`
	Until     int64 `json:"until"` // unix seconds; 0 when indefinite or inactive
}

// AwakeUpdated fires whenever keep-awake state changes.
var AwakeUpdated = mygo.NewEvent[AwakeState]("awake:updated")

const awakeMaxMinutes = 24 * 60

type awakeController struct {
	mu        sync.Mutex
	supported func() bool
	acquire   func(string) (uint32, error)
	release   func(uint32)
	now       func() time.Time
	afterFunc func(time.Duration, func()) *time.Timer
	onChange  func(AwakeState)

	active    bool
	assertion uint32
	until     time.Time
	timer     *time.Timer
	gen       uint64
}

func newAwakeController() *awakeController {
	return &awakeController{
		supported: awakeSupported,
		acquire:   awakeAcquireNative,
		release:   awakeReleaseNative,
		now:       time.Now,
		afterFunc: time.AfterFunc,
		onChange: func(st AwakeState) {
			_ = AwakeUpdated.Broadcast(st)
			if mygo.App.IsReady() {
				go func() {
					_ = applyGrowthLifecycle(loadGrowthConfig(growthDir()))
					refreshGrowthTray()
				}()
			}
		},
	}
}

var awakeCtrl *awakeController

func init() {
	awakeCtrl = newAwakeController()
}

func (c *awakeController) snapshotLocked() AwakeState {
	var until int64
	if c.active && !c.until.IsZero() {
		until = c.until.Unix()
	}
	return AwakeState{
		Supported: c.supported(),
		Active:    c.active,
		Until:     until,
	}
}

func (c *awakeController) state() AwakeState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotLocked()
}

func (c *awakeController) set(active bool, minutes int) (AwakeState, error) {
	if !c.supported() {
		return AwakeState{Supported: false}, codeError{Code: "unsupported"}
	}
	if minutes < 0 {
		minutes = 0
	}
	if minutes > awakeMaxMinutes {
		minutes = awakeMaxMinutes
	}

	c.mu.Lock()
	if !active {
		changed := c.active
		if c.timer != nil {
			c.timer.Stop()
			c.timer = nil
		}
		c.gen++
		oldID := c.assertion
		c.assertion = 0
		c.active = false
		c.until = time.Time{}
		st := c.snapshotLocked()
		c.mu.Unlock()
		if oldID != 0 {
			c.release(oldID)
		}
		if changed && c.onChange != nil {
			c.onChange(st)
		}
		return st, nil
	}

	if !c.active {
		id, err := c.acquire("Cleanzo Keep Awake")
		if err != nil {
			st := c.snapshotLocked()
			c.mu.Unlock()
			return st, err
		}
		c.assertion = id
		c.active = true
	}

	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.gen++
	myGen := c.gen
	if minutes > 0 {
		d := time.Duration(minutes) * time.Minute
		c.until = c.now().Add(d)
		c.timer = c.afterFunc(d, func() { c.expire(myGen) })
	} else {
		c.until = time.Time{}
	}
	st := c.snapshotLocked()
	c.mu.Unlock()
	if c.onChange != nil {
		c.onChange(st)
	}
	return st, nil
}

func (c *awakeController) expire(gen uint64) {
	c.mu.Lock()
	if !c.active || c.gen != gen {
		c.mu.Unlock()
		return
	}
	c.active = false
	c.until = time.Time{}
	c.timer = nil
	oldID := c.assertion
	c.assertion = 0
	st := c.snapshotLocked()
	c.mu.Unlock()
	if oldID != 0 {
		c.release(oldID)
	}
	if c.onChange != nil {
		c.onChange(st)
	}
}

func (c *awakeController) stop() {
	_, _ = c.set(false, 0)
}

func awakeActive() bool { return awakeCtrl.state().Active }
func awakeStop()        { awakeCtrl.stop() }

func awakeMenuLabel(text func(string, map[string]string) string) string {
	st := awakeCtrl.state()
	if !st.Active {
		return text("menubar.tray.awakeOff", nil)
	}
	if st.Until > 0 {
		clock := time.Unix(st.Until, 0).Format("15:04")
		return text("menubar.tray.awakeOnUntil", map[string]string{"time": clock})
	}
	return text("menubar.tray.awakeOn", nil)
}

// Awake reports the current keep-awake state.
func (Cleaner) Awake() AwakeState {
	return awakeCtrl.state()
}

// SetAwake enables or disables keep-awake, optionally for a duration in minutes (0 = indefinite).
func (Cleaner) SetAwake(active bool, minutes int) (AwakeState, error) {
	return awakeCtrl.set(active, minutes)
}
