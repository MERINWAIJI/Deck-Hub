package main

import (
	"errors"
	"math"
	"sync"
	"time"
)

// Only a driver could set the processor's own power limits. Instead, the
// limiter watches the power and moves the highest frequency that Windows
// allows, so that the power stays below what the user chose.

// plan is where the highest frequency is set.
type plan interface {
	// Cap allows mhz at most. 0 puts back what was there before.
	Cap(mhz int) error
}

const (
	limitMin, limitMax = 20, 150    // watts to choose from
	capMin, capMax     = 1200, 5400 // MHz; from capMax on there is no cap
	capStep            = 100
)

// nextCap is the frequency to allow after the processor drew watts while
// cap was allowed. It goes down fast and up slowly, and rests just below
// the limit.
func nextCap(cap int, watts, limit float64) int {
	const rest = 0.88 // of the limit
	f := float64(cap)
	switch {
	case watts > limit:
		// The power grows faster than the frequency.
		f = min(f*max(0.7, math.Pow(limit/watts, 0.6)), f-capStep)
	case watts < rest*limit:
		f = max(f+capStep, f*min(1.06, 1+(limit-watts)/limit/6))
	}
	return max(capMin, min(int(f)/capStep*capStep, capMax))
}

type limiter struct {
	plan  plan
	watts func() (float64, error)
	every time.Duration

	work sync.Mutex // one change of the plan at a time
	mu   sync.Mutex // for what follows
	at   int        // watts, 0 for no limit
	cap  int        // now allowed, 0 for no cap
	err  error
	stop chan struct{}
}

// Set limits the power to watts, or ends the limit with 0.
func (l *limiter) Set(watts int) error {
	if l.plan == nil {
		return errors.New("这台电脑不支持限制功率")
	}
	if watts != 0 && (watts < limitMin || watts > limitMax) {
		return errors.New("没有这个限制")
	}
	if watts != 0 {
		if _, err := l.watts(); err != nil {
			return errors.New("读不到 CPU 功率，没法限制")
		}
	}
	l.work.Lock()
	defer l.work.Unlock()
	l.mu.Lock()
	l.at = watts
	stop := l.stop
	if watts == 0 {
		l.stop, l.cap, l.err = nil, 0, nil
	} else if stop == nil {
		l.stop = make(chan struct{})
		go l.run(l.stop)
	}
	l.mu.Unlock()
	if watts != 0 {
		return nil
	}
	if stop != nil {
		close(stop)
	}
	return l.plan.Cap(0)
}

func (l *limiter) run(stop chan struct{}) {
	allowed := capMax
	for {
		select {
		case <-stop:
			return
		case <-time.After(l.every):
		}
		w, err := l.watts()
		if err != nil {
			continue
		}
		l.work.Lock()
		l.mu.Lock()
		at, live := l.at, l.stop == stop
		l.mu.Unlock()
		if !live { // ended meanwhile
			l.work.Unlock()
			return
		}
		if next := nextCap(allowed, w, float64(at)); next != allowed {
			set := next
			if next == capMax {
				set = 0
			}
			err := l.plan.Cap(set)
			if err == nil {
				allowed = next
			}
			l.mu.Lock()
			l.err = err
			if err == nil {
				l.cap = set
			}
			l.mu.Unlock()
		}
		l.work.Unlock()
	}
}

type limitView struct {
	Can   bool   `json:"can"`
	Watts int    `json:"watts"` // 0 for no limit
	MHz   int    `json:"mhz"`   // allowed now, 0 for no cap
	Error string `json:"error"`
}

func (l *limiter) view() limitView {
	l.mu.Lock()
	defer l.mu.Unlock()
	v := limitView{Can: l.plan != nil, Watts: l.at, MHz: l.cap}
	if l.err != nil {
		v.Error = l.err.Error()
	}
	return v
}

// setLimit limits the power of the CPU and keeps that for the next start.
func (c *core) setLimit(watts int) error {
	if err := c.limit.Set(watts); err != nil {
		return err
	}
	c.pollNow()
	return c.saveLimit(watts)
}
