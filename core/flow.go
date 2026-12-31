package main

import (
	"math"
	"time"
)

// Band is a pattern of colors along the keyboard: the color at x, which
// repeats at every whole number.
type Band func(x float64) (r, g, b byte)

// Flow is a band that moves from right to left, by its whole length in
// each period. The app draws it frame by frame.
type Flow struct {
	band   Band
	pulse  func(x, t float64) RGB // in place of band: t runs from 0 to 1 in each period
	period time.Duration
}

const flowFrame = 40 * time.Millisecond

// flowPeriod is how long a band takes to cross the keyboard, for a speed
// of 1 to 5.
func flowPeriod(speed int) time.Duration {
	return []time.Duration{9000, 6000, 4000, 2500, 1500}[speed-1] * time.Millisecond
}

// colors is what the lights of d show after t.
func (f Flow) colors(d Device, t time.Duration) []KeyColor {
	var ks []KeyColor
	shift := float64(t%f.period) / float64(f.period)
	for _, l := range d.Lights {
		if len(l.Cells) == 0 || d.Cols == 0 {
			continue
		}
		x := (float64(l.Cells[0]%d.Cols) + float64(len(l.Cells)-1)/2) / float64(d.Cols)
		var c RGB
		if f.pulse != nil {
			c = f.pulse(x, shift)
		} else {
			c[0], c[1], c[2] = f.band(x + shift)
		}
		for _, id := range append([]int{l.ID}, l.Also...) {
			ks = append(ks, KeyColor{id, c[0], c[1], c[2]})
		}
	}
	return ks
}

// rainbowBand is all of the rainbow.
func rainbowBand(_, _ RGB) Band {
	return func(x float64) (r, g, b byte) { c := hue(x); return c[0], c[1], c[2] }
}

// duoBand is a stretch of c1 and one of c2, blending into each other.
func duoBand(c1, c2 RGB) Band {
	return func(x float64) (r, g, b byte) {
		// 1 in the middle of c1, 0 in the middle of c2.
		t := math.Abs(2*(x-math.Floor(x)) - 1)
		t = max(0, min(1, (t-0.25)/0.5))
		c := mix(c2, c1, t*t*(3-2*t))
		return c[0], c[1], c[2]
	}
}

// startFlow plays f on d until the function it returns is called,
// which waits for the last frame. marks are the lights that stay white. A keyboard that goes away, as while the
// computer sleeps, is tried again.
func startFlow(t tools, d Device, f Flow, marks func(Device) []int) (stop func(), err error) {
	paint, closeDev, err := t.Stream(d)
	if err != nil {
		return nil, err
	}
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		start, wait := time.Now(), time.Duration(0)
		for {
			select {
			case <-quit:
				if closeDev != nil {
					closeDev()
				}
				return
			case <-time.After(wait):
			}
			wait = flowFrame
			if closeDev == nil {
				if paint, closeDev, err = t.Stream(d); err != nil {
					closeDev, wait = nil, 2*time.Second
					continue
				}
			}
			frame := time.Now()
			if paint(withMarks(f.colors(d, frame.Sub(start)), marks(d))) != nil {
				closeDev()
				closeDev, wait = nil, 2*time.Second
				continue
			}
			wait = max(0, flowFrame-time.Since(frame))
		}
	}()
	return func() { close(quit); <-done }, nil
}

func (f Flow) none() bool { return f.band == nil && f.pulse == nil }

// hue is the pure color at h of the rainbow, which repeats at every whole
// number.
func hue(h float64) RGB {
	h = (h - math.Floor(h)) * 6
	up := byte(math.Round(255 * (h - math.Floor(h))))
	switch int(h) {
	case 0:
		return RGB{255, up, 0}
	case 1:
		return RGB{255 - up, 255, 0}
	case 2:
		return RGB{0, 255, up}
	case 3:
		return RGB{0, 255 - up, 255}
	case 4:
		return RGB{up, 0, 255}
	}
	return RGB{255, 0, 255 - up}
}

// standIn draws an effect like e, one of the keyboard's own. The keyboard
// cannot hold single keys at a color during those, so this plays while a
// key is marked.
func standIn(e Effect, speed int, c1, c2 RGB) Flow {
	// glow is c, brightest where away is 0 and dark from width on.
	glow := func(c RGB, away, width float64) RGB {
		return mix(RGB{}, c, max(0, 1-math.Abs(away)/width))
	}
	breath := func(t float64) float64 { return 0.5 - 0.5*math.Cos(2*math.Pi*t) }
	f := Flow{period: flowPeriod(speed)}
	switch e.Name {
	case "彩虹循环":
		f.pulse = func(_, t float64) RGB { return hue(t) }
	case "呼吸":
		f.pulse = func(_, t float64) RGB { return mix(RGB{}, c1, breath(t)) }
	case "单色波浪":
		f.pulse = func(x, t float64) RGB { return mix(RGB{}, c1, breath(x+t)) }
	case "脉冲":
		f.pulse = func(_, t float64) RGB { return mix(c1, RGB{}, t) }
	case "混合脉冲":
		f.pulse = func(_, t float64) RGB { return mix(c1, c2, breath(t)) }
	case "夜行者":
		f.pulse = func(x, t float64) RGB { return glow(c1, x-math.Abs(2*t-1), 0.2) }
	case "激光":
		f.pulse = func(x, t float64) RGB { return glow(c1, math.Abs(x-0.5)-t/2, 0.15) }
	}
	return f
}
