package main

import (
	"slices"
	"time"
)

// The keys for G-mode, mute and the microphone. Dell's own software turns
// each white while what it switches is on or off; without it, this does.
// Mute and the microphone switch on two quick presses, so that a stray
// one changes nothing.

type funcKey int

const (
	keyG funcKey = iota
	keyMute
	keyMic
)

// funcKeyLights are the names of their lights in alien-tools' key maps.
var funcKeyLights = map[funcKey][]string{
	keyG:    {"F9"},
	keyMute: {"Mute", "Volume Mute"},
	keyMic:  {"Mic", "Mic Mute"},
}

// biosKeys are the keys that the BIOS reports, by their code there.
var biosKeys = map[uint16]funcKey{0x109: keyMute, 0x150: keyMic}

// pressedIn finds the keys in an event of the BIOS: blocks of a length, a
// type and as many codes as the length leaves.
func pressedIn(words []uint16) (ks []funcKey) {
	const typeKeys, typeKeysToo = 0x10, 0x00
	for len(words) > 1 && words[0] > 0 && int(words[0]) < len(words) {
		block := words[1 : 1+words[0]]
		words = words[1+words[0]:]
		if block[0] != typeKeys && block[0] != typeKeysToo {
			continue
		}
		for _, code := range block[1:] {
			if k, ok := biosKeys[code]; ok {
				ks = append(ks, k)
			}
		}
	}
	return ks
}

// doubleTime is how soon the second press has to follow the first.
const doubleTime = 500 * time.Millisecond

// doubles tells the second of two quick presses.
type doubles map[funcKey]time.Time

func (d doubles) press(k funcKey, now time.Time) bool {
	if first, ok := d[k]; ok && now.Sub(first) <= doubleTime {
		delete(d, k) // a third press starts anew
		return true
	}
	d[k] = now
	return false
}

// white is what a marked key shows.
var white = RGB{255, 255, 255}

// marksOn lists the lights of d to turn white.
func (c *core) marksOn(d Device) (ids []int) {
	on := c.marks.Load()
	if on == nil {
		return nil
	}
	for _, k := range *on {
		for _, l := range d.Lights {
			if slices.Contains(funcKeyLights[k], l.Name) {
				ids = append(append(ids, l.ID), l.Also...)
			}
		}
	}
	return ids
}

// withMarks turns the lights ids white in ks.
func withMarks(ks []KeyColor, ids []int) []KeyColor {
	if len(ids) == 0 {
		return ks
	}
	ks = slices.DeleteFunc(slices.Clone(ks), func(k KeyColor) bool { return slices.Contains(ids, k.ID) })
	for _, id := range ids {
		ks = append(ks, KeyColor{id, white[0], white[1], white[2]})
	}
	return ks
}

// mark has the keys on, and no others, shown white.
func (c *core) mark(on []funcKey) {
	c.lightWork.Lock()
	defer c.lightWork.Unlock()
	was := c.marks.Load()
	if c.leaving.Load() && len(on) > 0 || was != nil && slices.Equal(*was, on) || was == nil && len(on) == 0 {
		return
	}
	gone := map[int][]int{} // by device
	c.mu.Lock()
	devices, looks := c.devices, c.looks
	c.mu.Unlock()
	for _, d := range devices {
		gone[d.Index] = c.marksOn(d)
	}
	c.marks.Store(&on)
	for _, d := range devices {
		l, ok := looks[d.Index]
		ids := c.marksOn(d)
		if !ok || len(ids)+len(gone[d.Index]) == 0 {
			continue
		}
		switch {
		case l.effect && l.covered == (len(ids) > 0), l.flow.band != nil:
			// The frames to come show it.
		case l.effect:
			c.send(d, l)
		default:
			ks := slices.Clone(l.keys)
			for _, id := range gone[d.Index] { // unpainted ones go dark again
				if !slices.ContainsFunc(ks, func(k KeyColor) bool { return k.ID == id }) {
					ks = append(ks, KeyColor{ID: id})
				}
			}
			c.tools.Paint(d, withMarks(ks, ids))
		}
	}
}

// toggleGMode is what the G key does.
func (c *core) toggleGMode() error {
	c.poll() // in the tray, the last reading may be old
	c.mu.Lock()
	on := c.snap.GMode
	c.mu.Unlock()
	return c.setGMode(!on)
}
