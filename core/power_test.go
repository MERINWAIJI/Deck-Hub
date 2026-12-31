package main

import (
	"slices"
	"testing"
)

func TestPeaks(t *testing.T) {
	c := newCore(newDemo(), nil, nil)
	w := func(v float64) *float64 { return &v }
	c.count(Power{CPU: w(40.6), GPU: w(100)})
	c.count(Power{CPU: w(30), GPUAsleep: true})
	if c.peak != [2]float64{40.6, 100} || !slices.Equal(c.watts, [][2]int{{41, 100}, {30, -1}}) {
		t.Error(c.peak, c.watts)
	}
	c.count(Power{CPUMHz: 4100, GPUMHz: 1500, RAM: 8, RAMTotal: 32})
	if !slices.Equal(c.mhz, [][2]int{{-1, -1}, {-1, -1}, {4100, 1500}}) {
		t.Error(c.mhz)
	}
	if !slices.Equal(c.held, [][2]int{{-1, -1}, {-1, -1}, {25, -1}}) {
		t.Error(c.held)
	}
	c.resetPeak()
	c.count(Power{CPU: w(20)})
	if c.peak != [2]float64{20, 0} {
		t.Error(c.peak)
	}
	for range 2 * historyLen {
		c.count(Power{})
	}
	if len(c.times) != historyLen || !slices.IsSorted(c.times) {
		t.Errorf("%d times", len(c.times))
	}
	if len(c.watts) != historyLen {
		t.Error(len(c.watts))
	}
}

// What this computer can tell has to make sense.
func TestPowerMeter(t *testing.T) {
	var p powerMeter
	defer p.rest()
	for range 2 {
		w := p.read()
		for _, v := range []*float64{w.CPU, w.GPU} {
			if v == nil {
				t.Log("not read:", w)
			} else if *v <= 0 || *v > 400 {
				t.Error(*v)
			} else {
				t.Logf("%.1f W, limit %.0f", *v, w.GPULimit)
			}
		}
	}
	w := p.read()
	t.Logf("%d MHz, small %d; graphics %d of %d", w.CPUMHz, w.SmallMHz, w.GPUMHz, w.GPUTop)
	if w.CPU != nil && (w.CPUMHz < 400 || w.CPUMHz > 6500 || w.SmallMHz > w.CPUMHz+1000) {
		t.Error("the frequency makes no sense")
	}
	t.Logf("memory %d of %d MB, graphics %d of %d MB", w.RAM, w.RAMTotal, w.VRAM, w.VRAMTotal)
	if w.RAM <= 0 || w.RAM > w.RAMTotal || w.VRAM > w.VRAMTotal || w.GPU != nil && w.VRAMTotal == 0 {
		t.Error("the memory makes no sense")
	}
	if w.GPU != nil && (w.GPUMHz <= 0 || w.GPUMHz > w.GPUTop) {
		t.Error("the frequency of the graphics card makes no sense")
	}
	if err := nvml.Load(); err == nil && p.card == 0 && !nvidiaAsleep() {
		t.Error("the graphics card was not read")
	}
	if n := cardState(); n != 1 && n != 4 {
		t.Log("the state of the graphics card is", n)
	}
}
