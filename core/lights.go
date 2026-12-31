package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Device is a light device as `alienrgb-cli status` lists it.
type Device struct {
	Index  int     `json:"index"`
	Name   string  `json:"name"`
	VID    int     `json:"-"`
	PID    int     `json:"-"`
	API    int     `json:"api"` // 0 when inactive
	Lights []Light `json:"lights"`
	// Cols and Rows size the key map; 0 when the device has none.
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// Light is one light of a device, at cells of the device's key map.
type Light struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Cells []int  `json:"cells"`
	// Also are more lights under the same key.
	Also []int `json:"-"`
}

var (
	reDevice = regexp.MustCompile(`^Device #(\d+) - (.*), VID#(\d+), PID#(\d+), (?:APIv(\d+)|Inactive), \d+ lights`)
	reLight  = regexp.MustCompile(`^Light ID#(\d+) - (.*)$`)
)

func parseDevices(out string) []Device {
	var ds []Device
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		if m := reDevice.FindStringSubmatch(line); m != nil {
			ds = append(ds, Device{Index: atoi(m[1]), Name: m[2], VID: atoi(m[3]), PID: atoi(m[4]), API: atoi(m[5])})
		} else if m := reLight.FindStringSubmatch(line); m != nil && len(ds) > 0 {
			// The power button is a hardware light with its own command.
			if !strings.HasSuffix(m[2], "(Power button)") {
				d := &ds[len(ds)-1]
				d.Lights = append(d.Lights, Light{ID: atoi(m[1]), Name: m[2]})
			}
		}
	}
	return ds
}

// addKeyMap gives d the lights and layout alien-tools ships for it in
// Mappings/devices.csv, so that it works without naming lights by hand.
func addKeyMap(d *Device, csv string) {
	type grid struct{ id, cols, rows int }
	var (
		grids  []grid
		in     bool
		lights []Light
		used   = -1
	)
	for line := range strings.Lines(csv) {
		line = strings.TrimRight(strings.TrimSpace(line), ",")
		if len(line) < 3 {
			continue
		}
		f := strings.Split(strings.Trim(line, "'"), "','")
		switch f[0] {
		case "3":
			if in {
				goto done
			}
			grids = nil
		case "2":
			if !in && len(f) >= 4 {
				grids = append(grids, grid{atoi(f[1]), atoi(f[2]), atoi(f[3])})
			}
		case "0":
			if in {
				goto done
			}
			in = len(f) >= 3 && atoi(f[1]) == d.VID && atoi(f[2]) == d.PID
		case "1":
			if !in || len(f) < 4 {
				continue
			}
			l := Light{ID: atoi(f[1]), Name: f[3]}
			for i := 4; i+1 < len(f); i += 2 {
				if used < 0 {
					used = atoi(f[i])
				}
				if atoi(f[i]) == used {
					l.Cells = append(l.Cells, atoi(f[i+1]))
				}
			}
			// A light without a place is a second one under the wide key before it.
			if n := len(lights); len(l.Cells) == 0 && n > 0 && lights[n-1].Name == l.Name {
				lights[n-1].Also = append(lights[n-1].Also, l.ID)
				continue
			}
			lights = append(lights, l)
		}
	}
done:
	if len(lights) == 0 {
		return
	}
	d.Lights = lights
	for _, g := range grids {
		if g.id == used {
			d.Cols, d.Rows = g.cols, g.rows
		}
	}
}

func loadKeyMaps(ds []Device, toolsDir string) {
	csv, err := os.ReadFile(filepath.Join(toolsDir, "Mappings", "devices.csv"))
	if err != nil {
		return
	}
	for i := range ds {
		addKeyMap(&ds[i], string(csv))
	}
}

// KeyColor is the color of one light.
type KeyColor struct {
	ID      int
	R, G, B byte
}

// keyColors lists the lights of d that m paints, by light ID.
func keyColors(d Device, m map[int]RGB) []KeyColor {
	var ks []KeyColor
	for _, l := range d.Lights {
		if c, ok := m[l.ID]; ok {
			for _, id := range append([]int{l.ID}, l.Also...) {
				ks = append(ks, KeyColor{id, c[0], c[1], c[2]})
			}
		}
	}
	return ks
}

// colorArgs is how alienrgb-cli sets ks.
func colorArgs(d Device, ks []KeyColor) []string {
	args := make([]string, 0, len(ks))
	for _, k := range ks {
		args = append(args, fmt.Sprintf("setone=%d,%d,%d,%d,%d", d.Index, k.ID, k.R, k.G, k.B))
	}
	return args
}

// Effect is an effect of a whole device: one of the hardware's own, by
// its type, or a band of colors this app moves over the keys.
type Effect struct {
	Name   string
	Type   int
	Colors int // how many of the chosen colors it uses
	band   func(c1, c2 RGB) Band
	heir   string // of the hardware's own, takes over from a band when the app quits
}

// effectsOf lists what d can play. The types of the hardware's effects are
// those alienrgb-cli documents, but for two of APIv5, as seen on a Dell G16
// 7630. Type 3 without a color is a rainbow that moves from right to left.
// The app draws that one too, in brighter colors, as single keys can turn
// white in it without a break; the keyboard plays its own after the app.
// Type 4, documented as a dual-color wave, is not one and shows wrong
// colors on some keys, so the app plays that wave itself.
func effectsOf(d Device) []Effect {
	switch d.API {
	case 5:
		es := []Effect{
			{Name: "彩虹流光", Type: 3, band: rainbowBand, heir: "彩虹流光"},
			{Name: "双色波浪", Colors: 2, band: duoBand, heir: "单色波浪"},
			{Name: "彩虹循环", Type: 14},
			{Name: "呼吸", Type: 2, Colors: 1},
			{Name: "单色波浪", Type: 3, Colors: 1},
			{Name: "脉冲", Type: 8, Colors: 1},
			{Name: "混合脉冲", Type: 9, Colors: 2},
			{Name: "夜行者", Type: 10, Colors: 1},
			{Name: "激光", Type: 11, Colors: 1},
		}
		if d.Cols == 0 { // a band needs to know where the keys are
			es = slices.DeleteFunc(es, func(e Effect) bool { return e.Type == 0 })
			for i := range es {
				es[i].band = nil
			}
		}
		return es
	case 8:
		return []Effect{
			{Name: "呼吸", Type: 7, Colors: 1},
			{Name: "脉冲", Type: 2, Colors: 1},
			{Name: "光谱", Type: 8},
			{Name: "波浪", Type: 15, Colors: 1},
			{Name: "彩虹波浪", Type: 16},
			{Name: "环形波浪", Type: 17},
		}
	}
	return nil
}

// effectNamed returns the effect of d called name, if d has it.
func effectNamed(d Device, name string) (Effect, bool) {
	for _, e := range effectsOf(d) {
		if e.Name == name {
			return e, true
		}
	}
	return Effect{}, false
}

// effectArgs starts e, one of the hardware's own, on d. speed is 1 to 5.
func effectArgs(d Device, e Effect, speed int, c1, c2 RGB) []string {
	cmd := fmt.Sprintf("setglobal=%d,%d,1", d.Index, e.Type)
	for _, c := range []RGB{c1, c2}[:e.Colors] {
		// alienrgb-cli documents r, g, b but takes these as b, g, r (9.6.2).
		cmd += fmt.Sprintf(",%d,%d,%d", c[2], c[1], c[0])
	}
	// It divides the tempo by 50, and the device waits that long between
	// steps: the higher, the slower.
	return []string{fmt.Sprintf("settempo=%d", 50*(6-speed)), cmd}
}
