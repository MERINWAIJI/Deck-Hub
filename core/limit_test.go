package main

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// chip is a processor whose power grows with the frequency allowed, at a
// load from 0 to 1.
type chip struct {
	mu   sync.Mutex
	mhz  int
	load float64
	caps int
}

func (c *chip) Cap(mhz int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mhz = mhz
	c.caps++
	return nil
}

func (c *chip) watts() (float64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f := 4200.0 // what it can hold at full load
	if c.mhz != 0 {
		f = min(f, float64(c.mhz))
	}
	return 12 + c.load*100*math.Pow(f/4200, 2.4), nil
}

func (c *chip) set(load float64) { c.mu.Lock(); c.load = load; c.mu.Unlock() }

func TestLimiter(t *testing.T) {
	c := &chip{load: 1}
	l := &limiter{plan: c, watts: c.watts, every: time.Millisecond}
	for _, limit := range []int{30, 45, 80} {
		must(t, l.Set(limit))
		time.Sleep(300 * time.Millisecond)
		c.mu.Lock()
		caps := c.caps
		c.mu.Unlock()
		time.Sleep(50 * time.Millisecond)
		w, _ := c.watts()
		c.mu.Lock()
		moved := c.caps - caps
		c.mu.Unlock()
		if w > float64(limit) || w < 0.8*float64(limit) || moved > 2 {
			t.Errorf("limit %d: %.0f W, %d changes at rest", limit, w, moved)
		}
	}
	c.set(0.1) // nothing to hold back
	time.Sleep(200 * time.Millisecond)
	if v := l.view(); v.MHz != 0 || v.Watts != 80 {
		t.Errorf("idle %+v", v)
	}
	c.set(1)
	time.Sleep(100 * time.Millisecond)
	must(t, l.Set(0))
	time.Sleep(20 * time.Millisecond)
	if v := l.view(); c.mhz != 0 || v.Watts != 0 || v.MHz != 0 {
		t.Errorf("after the end %d %+v", c.mhz, v)
	}
	if l.Set(5) == nil || l.Set(500) == nil || (&limiter{}).Set(50) == nil {
		t.Error("took a limit that makes no sense")
	}
}

// The real plan gets back what it had, also from another run. This changes
// the frequency of this computer for a moment.
func TestWindowsPlan(t *testing.T) {
	if os.Getenv("DECK_PLAN") == "" {
		t.Skip("set DECK_PLAN=1 to change the power plan for a moment")
	}
	scheme, err := activeScheme()
	must(t, err)
	before := planBefore{Scheme: scheme}
	must(t, before.read())
	p := &windowsPlan{filepath.Join(t.TempDir(), "x", "before.json")}
	defer before.write()
	for _, mhz := range []int{3000, 2500} {
		must(t, p.Cap(mhz))
		now := planBefore{Scheme: scheme}
		must(t, now.read())
		if now.MHz != [4]uint32{uint32(mhz), uint32(mhz), uint32(mhz), uint32(mhz)} {
			t.Error(now)
		}
	}
	must(t, (&windowsPlan{p.file}).Cap(0))
	now := planBefore{Scheme: scheme}
	must(t, now.read())
	if now != before || p.saved() != nil {
		t.Error(now, before)
	}
	t.Log("had and has", now.MHz)
}

// The limit on this computer, at full load.
func TestLimiterHere(t *testing.T) {
	if os.Getenv("DECK_PLAN") == "" {
		t.Skip("set DECK_PLAN=1 to load the processor for half a minute")
	}
	var forLimiter, forUs powerMeter
	l := &limiter{plan: &windowsPlan{filepath.Join(t.TempDir(), "before.json")}, watts: forLimiter.cpuWatts, every: time.Second}
	defer l.Set(0)
	stop := make(chan struct{})
	defer close(stop)
	for range runtime.NumCPU() {
		go func() {
			for x := 1.0; ; x = math.Sqrt(x + 1) {
				select {
				case <-stop:
					return
				default:
				}
			}
		}()
	}
	over := func(d time.Duration) float64 { // the average
		forUs.cpuWatts()
		time.Sleep(d)
		w, err := forUs.cpuWatts()
		must(t, err)
		return w
	}
	t.Logf("free: %.0f W", over(3*time.Second))
	for _, limit := range []int{45, 30} {
		must(t, l.Set(limit))
		for i := range 4 {
			w := over(2 * time.Second)
			t.Logf("limit %d, after %d s: %.1f W, %d MHz", limit, 2*i+2, w, l.view().MHz)
			if i == 3 && w > 1.05*float64(limit) {
				t.Error("too much")
			}
		}
	}
	must(t, l.Set(0))
	time.Sleep(time.Second)
	t.Logf("free again: %.0f W", over(3*time.Second))
}

// Leaving the app ends the limit but keeps the choice.
func TestLeaveEndsLimit(t *testing.T) {
	c, _ := testCore(t)
	p := &chip{load: 1}
	kept := -1
	c.limit = &limiter{plan: p, watts: p.watts, every: time.Millisecond}
	c.saveLimit = func(w int) error { kept = w; return nil }
	must(t, c.setLimit(40))
	time.Sleep(60 * time.Millisecond)
	p.mu.Lock()
	held := p.mhz
	p.mu.Unlock()
	c.leave()
	time.Sleep(20 * time.Millisecond)
	p.mu.Lock()
	defer p.mu.Unlock()
	if held == 0 || p.mhz != 0 || kept != 40 {
		t.Errorf("held at %d, left at %d, kept %d", held, p.mhz, kept)
	}
}
