package main

import (
	"maps"
	"os"
	"testing"
	"time"
)

type vols = map[string]int

func volumes(as []soundApp) vols {
	m := vols{}
	for _, a := range as {
		m[a.ID] = a.Volume
	}
	return m
}

// expect checks what is set and what the window shows.
func expect(t *testing.T, d *demoSounds, b *booster, set, shown vols) {
	t.Helper()
	if got := volumes(d.v.Apps); !maps.Equal(got, set) {
		t.Errorf("set %v, want %v", got, set)
	}
	v, err := b.View()
	must(t, err)
	if got := volumes(v.Apps); !maps.Equal(got, shown) {
		t.Errorf("shown %v, want %v", got, shown)
	}
}

func boosted(kept *boost) (*demoSounds, *booster) {
	d := newDemoSounds()
	return d, newBooster(d, boost{}, func(b boost) error { *kept = b; return nil })
}

func TestBoost(t *testing.T) {
	var kept boost
	d, b := boosted(&kept)
	expect(t, d, b, vols{"system": 100, "game": 70, "chrome": 35, "qq": 100}, vols{"system": 100, "game": 70, "chrome": 35, "qq": 100})
	must(t, b.SetAppVolume("game", 120))
	for range 50 { // time alone changes nothing
		must(t, b.hold())
	}
	expect(t, d, b, vols{"system": 83, "game": 100, "chrome": 29, "qq": 83}, vols{"system": 100, "game": 120, "chrome": 35, "qq": 100})

	// One that comes later, and one that sets itself louder.
	d.v.Apps = append(d.v.Apps, soundApp{ID: "new", Volume: 100})
	d.SetAppVolume("chrome", 60)
	must(t, b.hold())
	expect(t, d, b, vols{"system": 83, "game": 100, "chrome": 50, "qq": 83, "new": 83}, vols{"system": 100, "game": 120, "chrome": 60, "qq": 100, "new": 100})

	// Up and down, as a slider moves.
	for v := 119; v > 105; v-- {
		must(t, b.SetAppVolume("game", v))
	}
	must(t, b.SetAppVolume("game", 110))
	must(t, b.SetAppVolume("new", 40))
	expect(t, d, b, vols{"system": 91, "game": 100, "chrome": 55, "qq": 91, "new": 36}, vols{"system": 100, "game": 110, "chrome": 60, "qq": 100, "new": 40})

	// Another takes its place.
	must(t, b.SetAppVolume("qq", 120))
	expect(t, d, b, vols{"system": 83, "game": 83, "chrome": 50, "qq": 100, "new": 33}, vols{"system": 100, "game": 100, "chrome": 60, "qq": 120, "new": 40})

	// It leaves, and comes back at what Windows remembers.
	all := d.v.Apps
	d.v.Apps = append(append([]soundApp{}, all[:3]...), all[4])
	must(t, b.hold())
	expect(t, d, b, vols{"system": 100, "game": 100, "chrome": 60, "new": 40}, vols{"system": 100, "game": 100, "chrome": 60, "new": 40})
	d.v.Apps = append(d.v.Apps, soundApp{ID: "qq", Volume: 100})
	must(t, b.hold())
	expect(t, d, b, vols{"system": 83, "game": 83, "chrome": 50, "qq": 100, "new": 33}, vols{"system": 100, "game": 100, "chrome": 60, "qq": 120, "new": 40})

	// The end of it, with one away that comes back later.
	away := d.v.Apps[0]
	d.v.Apps = d.v.Apps[1:]
	must(t, b.SetAppVolume("qq", 90))
	end := vols{"game": 100, "chrome": 60, "qq": 90, "new": 40}
	expect(t, d, b, end, end)
	if kept.App != "" || len(kept.Held) != 1 {
		t.Errorf("kept %+v", kept)
	}
	d.v.Apps = append(d.v.Apps, away)
	must(t, b.hold())
	end["system"] = 100
	expect(t, d, b, end, end)
	if len(kept.Held) != 0 {
		t.Errorf("kept %+v", kept)
	}
}

// Quitting puts the volumes back and the next start holds them again;
// after a crash it goes on from what was held.
func TestBoostRestart(t *testing.T) {
	var kept boost
	d, b := boosted(&kept)
	must(t, b.SetAppVolume("game", 120))
	crashed, held := kept, volumes(d.v.Apps)
	b.Leave()
	b.run() // ends at once
	if got := volumes(d.v.Apps); !maps.Equal(got, vols{"system": 100, "game": 100, "chrome": 35, "qq": 100}) {
		t.Error(got)
	}
	if kept.App != "game" || kept.Level != 120 || len(kept.Held) != 0 {
		t.Errorf("kept %+v", kept)
	}
	shown := vols{"system": 100, "game": 120, "chrome": 35, "qq": 100}
	for _, from := range []boost{kept, crashed} {
		b = newBooster(d, from, func(boost) error { return nil })
		must(t, b.hold())
		expect(t, d, b, held, shown)
	}
}

// A program that plays in two ways keeps the two apart.
func TestBoostSessions(t *testing.T) {
	d := newDemoSounds()
	d.v.Apps = []soundApp{{ID: "a", Volume: 100}, {ID: "a", Volume: 30}, {ID: "b", Volume: 60}}
	b := newBooster(d, boost{}, func(boost) error { return nil })
	must(t, b.SetAppVolume("b", 120))
	for range 50 {
		must(t, b.hold())
	}
	if d.v.Apps[0].Volume != 83 || d.v.Apps[1].Volume != 25 {
		t.Error(d.v.Apps)
	}
	must(t, b.SetAppVolume("b", 60))
	if d.v.Apps[0].Volume != 100 || d.v.Apps[1].Volume != 30 || d.v.Apps[2].Volume != 60 {
		t.Error(d.v.Apps)
	}
}

// On this computer, for a moment: DECK_SOUND=1 has a program at 110 %,
// so that the others that play are turned down, and puts them back.
func TestBoostHere(t *testing.T) {
	if os.Getenv("DECK_SOUND") == "" {
		t.Skip("set DECK_SOUND=1 to turn down the programs that play for a moment")
	}
	w := &windowsSounds{}
	was, err := w.View()
	must(t, err)
	if len(was.Apps) < 2 {
		t.Skip("needs two programs with sound")
	}
	first := was.Apps[0]
	b := newBooster(w, boost{}, func(boost) error { return nil })
	defer w.SetAppVolume(first.ID, first.Volume)
	defer b.Leave()
	must(t, b.SetAppVolume(first.ID, 110))
	go b.run()
	time.Sleep(700 * time.Millisecond)
	now, err := w.View()
	must(t, err)
	t.Logf("held: %+v", now.Apps)
	for _, a := range now.Apps {
		if a.ID != first.ID && a.Volume > beside(100, 110) {
			t.Errorf("%s is at %d", a.Name, a.Volume)
		}
	}
	must(t, b.SetAppVolume(first.ID, first.Volume))
	now, err = w.View()
	must(t, err)
	want := volumes(was.Apps)
	for id, v := range volumes(now.Apps) {
		if o, ok := want[id]; ok && o != v {
			t.Errorf("%s is at %d, was at %d", id, v, o)
		}
	}
}
