package main

import "slices"

// sounds is where the sound devices and the programs that play are: this
// computer or the demo.
type sounds interface {
	View() (soundView, error)
	Use(device string) error // for everything, calls too
	SetVolume(device string, percent int) error
	Mute(device string, on bool) error
	SetAppVolume(app string, percent int) error
	MuteApp(app string, on bool) error
	// Adjust sets all that programs play to what to tells for it, from
	// the program and the volume now.
	Adjust(to func(app string, percent int) int) error
}

type soundView struct {
	Out  []soundDevice `json:"out"`
	In   []soundDevice `json:"in"`
	Apps []soundApp    `json:"apps"`

	Level int `json:"level"` // of the program above 100 %, or 100 (boost.go)
}

type soundDevice struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Used   bool   `json:"used"`
	Volume int    `json:"volume"` // in percent
	Muted  bool   `json:"muted"`
}

// soundApp is a program with all that it plays.
type soundApp struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Playing bool   `json:"playing"`
	Volume  int    `json:"volume"`
	Muted   bool   `json:"muted"`
}

// addApp adds what a program plays to as. A program that plays in several
// ways shows the loudest of them, and as muted once they all are.
func addApp(as []soundApp, a soundApp) []soundApp {
	i := slices.IndexFunc(as, func(o soundApp) bool { return o.ID == a.ID })
	if i < 0 {
		return append(as, a)
	}
	o := &as[i]
	o.Playing = o.Playing || a.Playing
	o.Muted = o.Muted && a.Muted
	o.Volume = max(o.Volume, a.Volume)
	return as
}

// demoSounds are devices and programs that are not there.
type demoSounds struct{ v soundView }

func newDemoSounds() *demoSounds {
	return &demoSounds{v: soundView{
		Out: []soundDevice{{"o1", "扬声器 (Realtek(R) Audio)", true, 45, false}, {"o2", "耳机 (WH-1000XM5)", false, 60, false}, {"o3", "DELL S2722DGM (NVIDIA High Definition Audio)", false, 100, true}},
		In:  []soundDevice{{"i1", "麦克风阵列 (Realtek(R) Audio)", true, 80, false}, {"i2", "耳机 (WH-1000XM5)", false, 100, false}},
		Apps: []soundApp{{"system", "系统声音", false, 100, false}, {"game", "Starfield", true, 70, false},
			{"chrome", "Google Chrome", true, 35, false}, {"qq", "QQ", false, 100, true}},
	}}
}

func (d *demoSounds) View() (soundView, error) {
	return soundView{Out: slices.Clone(d.v.Out), In: slices.Clone(d.v.In), Apps: slices.Clone(d.v.Apps)}, nil
}

func (d *demoSounds) Use(id string) error {
	for _, l := range [][]soundDevice{d.v.Out, d.v.In} {
		if slices.ContainsFunc(l, func(o soundDevice) bool { return o.ID == id }) {
			for i := range l {
				l[i].Used = l[i].ID == id
			}
		}
	}
	return nil
}

func (d *demoSounds) device(id string, change func(*soundDevice)) error {
	for _, l := range [][]soundDevice{d.v.Out, d.v.In} {
		for i := range l {
			if l[i].ID == id {
				change(&l[i])
			}
		}
	}
	return nil
}

func (d *demoSounds) app(id string, change func(*soundApp)) error {
	for i := range d.v.Apps {
		if d.v.Apps[i].ID == id {
			change(&d.v.Apps[i])
		}
	}
	return nil
}

func (d *demoSounds) SetVolume(id string, v int) error {
	return d.device(id, func(o *soundDevice) { o.Volume = v })
}

func (d *demoSounds) Mute(id string, on bool) error {
	return d.device(id, func(o *soundDevice) { o.Muted = on })
}

func (d *demoSounds) SetAppVolume(id string, v int) error {
	return d.app(id, func(o *soundApp) { o.Volume = v })
}

func (d *demoSounds) MuteApp(id string, on bool) error {
	return d.app(id, func(o *soundApp) { o.Muted = on })
}

func (d *demoSounds) Adjust(to func(string, int) int) error {
	for i := range d.v.Apps {
		d.v.Apps[i].Volume = to(d.v.Apps[i].ID, d.v.Apps[i].Volume)
	}
	return nil
}
