package main

import (
	"errors"
	"reflect"
	"slices"
	"sync"
	"time"
)

// Windows makes no program louder than 100 %. For one that the user sets
// to more, all others are turned down in proportion while it is there,
// also those that start later: beside a program at 120 %, one at 60 %
// is set to 50 %. So only one can be above 100 %, and it is the loudest.

const (
	fullVolume = 100
	mostVolume = 120
)

// boost is the program above 100 % and what was done to the others for
// it. It is kept in the settings: Windows remembers the volume of a
// program after it ended, so what to put back is remembered as well.
type boost struct {
	App   string            `json:"app,omitempty"` // none if none is
	Level int               `json:"level,omitempty"`
	Held  map[string][]hold `json:"held,omitempty"` // several if a program plays in several ways
}

// hold is a volume that was changed.
type hold struct {
	Want int `json:"want"` // chosen by the user or the program
	At   int `json:"at"`   // set in its place
}

// beside is the volume to set for one that should be at want while
// another is at level.
func beside(want, level int) int {
	return (want*fullVolume + level/2) / max(level, fullVolume)
}

// wanted is the volume that a program at v should have by itself. Whoever
// sets another volume than the one held wants that one from then on.
func (b *boost) wanted(id string, v int) int {
	for _, h := range b.Held[id] {
		if h.At == v {
			return h.Want
		}
	}
	return v
}

// booster holds the volumes as the boost asks.
type booster struct {
	sounds sounds
	save   func(boost) error
	every  time.Duration // between two looks while the program is there
	idle   time.Duration // while it is not
	rare   time.Duration // while something is still to be put back

	mu   sync.Mutex
	now  boost
	here bool // the program was there at the last look
	wake chan struct{}
	done bool
}

func newBooster(s sounds, b boost, save func(boost) error) *booster {
	return &booster{sounds: s, now: b, save: save, every: 300 * time.Millisecond, idle: time.Second, rare: 5 * time.Second, wake: make(chan struct{}, 1)}
}

func (b *booster) run() {
	for {
		b.mu.Lock()
		if b.done {
			b.mu.Unlock()
			return
		}
		b.hold()
		var next <-chan time.Time
		switch {
		case b.here:
			next = time.After(b.every)
		case b.now.App != "":
			next = time.After(b.idle)
		case len(b.now.Held) > 0:
			next = time.After(b.rare)
		}
		b.mu.Unlock()
		select {
		case <-next:
		case <-b.wake:
		}
	}
}

// hold sets the volumes that are not as they should be. b.mu is held.
func (b *booster) hold() error {
	if b.now.App == "" {
		b.here = false
		if len(b.now.Held) == 0 {
			return nil
		}
	}
	was := b.here
	err := b.pass()
	if err == nil && b.here != was { // it came or left: the others follow
		err = b.pass()
	}
	return err
}

func (b *booster) pass() error {
	level := fullVolume
	if b.here {
		level = b.now.Level
	}
	here, changed := false, map[string]bool{}
	seen := map[string][]hold{}
	err := b.sounds.Adjust(func(id string, v int) int {
		if id == b.now.App {
			here = true
			return fullVolume
		}
		want := b.now.wanted(id, v)
		h := hold{want, beside(want, level)}
		if !slices.ContainsFunc(b.now.Held[id], func(o hold) bool { return o.At == v }) {
			changed[id] = true
		}
		if !slices.Contains(seen[id], h) {
			seen[id] = append(seen[id], h)
		}
		return h.At
	})
	if err != nil {
		return err // perhaps not all were seen
	}
	b.here = here
	held := map[string][]hold{}
	for id, hs := range b.now.Held {
		if id == b.now.App {
			continue
		}
		if seen[id] == nil {
			held[id] = hs // not there now, at what was held
			continue
		}
		if changed[id] {
			continue // what it was at before counts no more
		}
		for _, h := range hs { // one of its ways may be gone for now
			if !slices.ContainsFunc(seen[id], func(o hold) bool { return o.Want == h.Want }) {
				seen[id] = append(seen[id], h)
			}
		}
	}
	for id, hs := range seen {
		if hs = slices.DeleteFunc(hs, func(h hold) bool { return h.Want == h.At }); len(hs) > 0 {
			held[id] = hs
		}
	}
	return b.keep(held)
}

func (b *booster) keep(held map[string][]hold) error {
	if len(held) == 0 && len(b.now.Held) == 0 || reflect.DeepEqual(held, b.now.Held) {
		return nil
	}
	b.now.Held = held
	return b.save(b.now)
}

// SetAppVolume sets the volume of a program, up to mostVolume. Above
// fullVolume it takes the place of the one that was there before.
func (b *booster) SetAppVolume(id string, v int) error {
	v = max(0, min(v, mostVolume))
	b.mu.Lock()
	defer b.mu.Unlock()
	was := b.now
	level := fullVolume
	if b.here && was.App != id {
		level = was.Level
	}
	at := fullVolume
	if v <= fullVolume {
		at = beside(v, level)
	}
	if err := b.sounds.SetAppVolume(id, at); err != nil {
		return err
	}
	held := map[string][]hold{}
	for k, hs := range was.Held {
		if k != id {
			held[k] = hs
		}
	}
	switch {
	case v > fullVolume:
		b.now.App, b.now.Level, b.here = id, v, true
	case was.App == id:
		b.now.App, b.now.Level, b.here = "", 0, false
	}
	if v <= fullVolume && at != v {
		held[id] = []hold{{v, at}}
	}
	err := b.keep(held)
	if b.now.App != was.App || b.now.Level != was.Level {
		err = errors.Join(err, b.save(b.now))
	}
	err = errors.Join(err, b.hold())
	b.stir()
	return err
}

func (b *booster) stir() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// View shows the volumes as they were chosen, not as they are held.
func (b *booster) View() (soundView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	v, err := b.sounds.View()
	v.Level = fullVolume
	for i := range v.Apps {
		a := &v.Apps[i]
		if a.ID == b.now.App {
			a.Volume, v.Level = b.now.Level, b.now.Level
		} else {
			a.Volume = b.now.wanted(a.ID, a.Volume)
		}
	}
	return v, err
}

// Leave puts the volumes back while the app does not run. The boost stays
// chosen for the next start.
func (b *booster) Leave() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.done {
		return
	}
	b.done = true
	app, level, save := b.now.App, b.now.Level, b.save
	b.save = func(o boost) error { o.App, o.Level = app, level; return save(o) }
	b.now.App = ""
	b.hold()
	b.stir()
}
