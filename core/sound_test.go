package main

import (
	"slices"
	"testing"
	"unsafe"
)

func TestAddApp(t *testing.T) {
	var as []soundApp
	for _, a := range []soundApp{{"a", "A", false, 40, true}, {"b", "B", false, 10, true}, {"a", "A", true, 70, false}} {
		as = addApp(as, a)
	}
	if !slices.Equal(as, []soundApp{{"a", "A", true, 70, false}, {"b", "B", false, 10, true}}) {
		t.Error(as)
	}
}

func usedOf(ds []soundDevice) (d soundDevice) {
	for _, o := range ds {
		if o.Used {
			d = o
		}
	}
	return d
}

// sameForCalls tells whether calls use the device id as well.
func (w *windowsSounds) sameForCalls(id string) (same bool) {
	w.open(func(list *comObject) error {
		for _, flow := range []uintptr{speakers, microphone} {
			var dev *comObject
			if list.call(enumeratorDefault, flow, forCalls, uintptr(unsafe.Pointer(&dev))) == nil {
				same = same || idOf(dev) == id
				dev.release()
			}
		}
		return nil
	})
	return same
}

// On this computer, setting what is set already changes nothing.
func TestSoundsHere(t *testing.T) {
	w := &windowsSounds{}
	was, err := w.View()
	if err != nil {
		t.Skip(err)
	}
	t.Logf("%+v", was)
	for _, d := range []soundDevice{usedOf(was.Out), usedOf(was.In)} {
		if d.ID == "" {
			continue
		}
		if w.sameForCalls(d.ID) {
			must(t, w.Use(d.ID))
		}
		must(t, w.Mute(d.ID, d.Muted))
		must(t, w.device(d.ID, func(vol *comObject) error { // the very number, not the rounded one
			var v uint32
			if err := vol.call(volumeGet, uintptr(unsafe.Pointer(&v))); err != nil {
				return err
			}
			return vol.call(volumeSet, uintptr(v), 0)
		}))
	}
	for _, a := range was.Apps {
		must(t, w.app(a.ID, func(vol *comObject) error {
			v, m, err := vol.level(simpleGet, simpleGetMute)
			must(t, err)
			must(t, vol.setMute(simpleSetMute, m))
			return vol.setLevel(simpleSet, v)
		}))
	}
	now, err := w.View()
	must(t, err)
	if usedOf(now.Out) != usedOf(was.Out) || usedOf(now.In) != usedOf(was.In) {
		t.Errorf("now %+v", now)
	}
	if err := w.SetAppVolume("no such program", 50); err == nil {
		t.Error("set the volume of nothing")
	}
	if err := w.SetVolume("no such device", 50); err == nil {
		t.Error("set the volume of no device")
	}
}
