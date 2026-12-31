package main

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPressedIn(t *testing.T) {
	event := func(ws ...uint16) []uint16 { return append(ws, make([]uint16, 60)...) }
	for _, c := range []struct {
		words []uint16
		want  []funcKey
	}{
		{event(2, 0x10, 0x109), []funcKey{keyMute}}, // as a G16 7630 sends them
		{event(2, 0x10, 0x150), []funcKey{keyMic}},
		{event(2, 0x10, 0x151), nil},
		{event(2, 0x11, 0x109), nil},
		{event(2, 0x10, 0x150, 3, 0x10, 1, 0x109), []funcKey{keyMic, keyMute}},
		{[]uint16{9, 0x10, 0x109}, nil},
		{nil, nil},
	} {
		if got := pressedIn(c.words); !slices.Equal(got, c.want) {
			t.Errorf("%x: %v", c.words, got)
		}
	}
}

func TestDoubles(t *testing.T) {
	d, t0 := doubles{}, time.Now()
	for _, c := range []struct {
		key  funcKey
		ms   int
		want bool
	}{
		{keyMic, 0, false}, {keyMic, 900, false}, {keyMic, 1200, true}, // too slow, then in time
		{keyMic, 1400, false},                        // the third of a kind
		{keyMute, 1500, false}, {keyMic, 1700, true}, // each key on its own
	} {
		if got := d.press(c.key, t0.Add(time.Duration(c.ms)*time.Millisecond)); got != c.want {
			t.Errorf("%v at %d ms: %v", c.key, c.ms, got)
		}
	}
}

// board records what the keyboard was told and last showed.
type board struct {
	*demo
	mu    sync.Mutex
	cmds  []string
	keys  map[int]RGB
	alone bool // it plays its own effect
}

func (b *board) RGB(args ...string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, a := range args {
		b.cmds = append(b.cmds, a)
		if strings.HasPrefix(a, "setglobal=") {
			b.alone = a != "setglobal=0,0,1"
		}
	}
	return "Done.", nil
}

func (b *board) Paint(_ Device, ks []KeyColor) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.keys == nil {
		b.keys = map[int]RGB{}
	}
	for _, k := range ks {
		b.keys[k.ID] = RGB{k.R, k.G, k.B}
	}
	return nil
}

func (b *board) Stream(d Device) (func([]KeyColor) error, func(), error) {
	return func(ks []KeyColor) error { return b.Paint(d, ks) }, func() {}, nil
}

func (b *board) shows(id int) (c RGB, alone bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.keys[id], b.alone
}

func TestMarks(t *testing.T) {
	b := &board{demo: newDemo()}
	c := newCore(b, nil, nil)
	d := Device{API: 5, VID: 1, PID: 2, Cols: 4, Rows: 1, Lights: []Light{
		{ID: 9, Name: "F9", Cells: []int{0}}, {ID: 16, Name: "Mute", Cells: []int{1}},
		{ID: 19, Name: "Mic", Cells: []int{2}}, {ID: 5, Name: "A", Cells: []int{3}}}}
	c.devices = []Device{d}
	frame := func() { time.Sleep(3 * flowFrame) }

	for _, e := range effectsOf(d) {
		if e.band == nil && standIn(e, 3, RGB{}, RGB{}).none() {
			t.Errorf("%s has no stand-in", e.Name)
		}
		if err := c.show(savedLook{Device: d.key(), Effect: e.Name, Speed: 3, Color: RGB{255, 0, 0}}); err != nil {
			t.Fatal(err)
		}
		_, own := b.shows(0)
		c.mark([]funcKey{keyMic})
		frame()
		if mic, alone := b.shows(19); mic != white || alone {
			t.Errorf("%s: mic %v, alone %v", e.Name, mic, alone)
		}
		c.mark([]funcKey{keyG, keyMute})
		frame()
		g, _ := b.shows(9)
		mute, _ := b.shows(16)
		if mic, _ := b.shows(19); g != white || mute != white || mic == white {
			t.Errorf("%s: G %v, mute %v, mic %v", e.Name, g, mute, mic)
		}
		c.mark(nil)
		frame()
		if _, alone := b.shows(0); alone != own {
			t.Errorf("%s: alone %v after, %v before", e.Name, alone, own)
		}
	}

	// Painted keys get their color back, others go dark.
	if err := c.show(savedLook{Device: d.key(), Keys: map[int]RGB{9: {1, 2, 3}, 5: {4, 5, 6}}}); err != nil {
		t.Fatal(err)
	}
	c.mark([]funcKey{keyG, keyMic})
	if g, _ := b.shows(9); g != white {
		t.Error("G", g)
	}
	c.mark(nil)
	g, _ := b.shows(9)
	if mic, _ := b.shows(19); g != (RGB{1, 2, 3}) || mic != (RGB{}) {
		t.Error("G", g, "mic", mic)
	}

	// After the app quits the keyboard plays its own effect, with no key white.
	c.show(savedLook{Device: d.key(), Effect: "彩虹流光", Speed: 3})
	c.mark([]funcKey{keyMute})
	c.leave()
	c.mark([]funcKey{keyMute})
	if _, alone := b.shows(0); !alone {
		t.Error("the keyboard was left without its effect")
	}
}

// Setting what is set already goes unnoticed.
func TestMute(t *testing.T) {
	inCOM(func() {
		for _, flow := range []uintptr{speakers, microphone} {
			was, err := muted(flow)
			if err != nil {
				t.Log(err)
				continue
			}
			if err := setMuted(flow, was); err != nil {
				t.Error(err)
			}
			if now, err := muted(flow); err != nil || now != was {
				t.Error(now, err)
			}
		}
	})
}

// The rainbow goes on without a break while keys turn white and back, and
// the keyboard's own follows once the app quits.
func TestRainbowKeepsGoing(t *testing.T) {
	b := &board{demo: newDemo()}
	c := newCore(b, nil, nil)
	d := Device{API: 5, Cols: 2, Rows: 1, Lights: []Light{{ID: 16, Name: "Mute", Cells: []int{0}}, {ID: 5, Name: "A", Cells: []int{1}}}}
	c.devices = []Device{d}
	if err := c.show(savedLook{Device: d.key(), Effect: "彩虹流光", Speed: 3}); err != nil {
		t.Fatal(err)
	}
	stop, cmds := c.stopFlow, len(b.cmds)
	c.mark([]funcKey{keyMute})
	time.Sleep(3 * flowFrame)
	if mute, _ := b.shows(16); mute != white {
		t.Error("mute", mute)
	}
	c.mark(nil)
	time.Sleep(3 * flowFrame)
	if mute, _ := b.shows(16); mute == white {
		t.Error("mute stayed white")
	}
	if stop == nil || len(b.cmds) != cmds {
		t.Errorf("the keyboard was told %q", b.cmds[cmds:])
	}
	c.leave()
	if got := strings.Join(b.cmds[cmds:], " "); got != "settempo=150 setglobal=0,3,1" {
		t.Errorf("at the end: %s", got)
	}
	if es := effectsOf(Device{API: 5}); es[0].Name != "彩虹流光" || es[0].band != nil {
		t.Error("without a key map the keyboard has to play it")
	}
}
