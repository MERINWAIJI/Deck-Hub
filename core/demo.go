package main

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
)

// demo answers like the command-line tools do, for a machine that is not
// there: `alien-deck -demo` shows the whole interface without hardware or
// administrator rights.
type demo struct {
	start time.Time
	order []int
	power int
	boost [2]int
	tcc   int
}

func newDemo() *demo {
	return &demo{start: time.Now(), order: []int{0, 0xa0, 0xa1, 0xa3, 0xa5}, power: 0xa0, tcc: 100}
}

func (d *demo) Fan(args ...string) (string, error) {
	var b strings.Builder
	b.WriteString("AlienFan-CLI v9.6.0.1\nSupported hardware (3) detected, 2 fans, 3 sensors, 5 power states, G-Mode, TCC.\n")
	t := time.Since(d.start).Seconds()
	kinds := []string{"CPU", "GPU"}
	pct := func(i int) int {
		if d.power == modeGMode {
			return 97
		}
		return min(100, 38+d.boost[i]*6/10+int(4*math.Sin(t/9+float64(i))))
	}
	for _, a := range args {
		cmd, val, _ := strings.Cut(a, "=")
		switch cmd {
		case "rpm", "percent", "getfans":
			for i, k := range kinds {
				switch cmd {
				case "rpm":
					fmt.Fprintf(&b, "Fan %s %d RPM: %d\n", k, i, pct(i)*51)
				case "percent":
					fmt.Fprintf(&b, "Fan %s %d Percent: %d\n", k, i, pct(i))
				default:
					fmt.Fprintf(&b, "Fan %s %d boost: %d\n", k, i, d.boost[i])
				}
			}
		case "temp":
			fmt.Fprintf(&b, "CPU Internal Thermistor: %d\nGPU Internal Thermistor: %d\nMotherboard Thermistor: 46\nESIF sensor 0: 61\nESIF sensor 1: 58\nESIF sensor 2: 30\nSSD sensor 0: 0\nSSD sensor 1: 44\n",
				int(66+9*math.Sin(t/11)+4*math.Sin(t/3)), int(57+6*math.Sin(t/17)))
		case "getpower":
			fmt.Fprintf(&b, "Power mode: Level %d (%x)\n", d.power, d.power)
		case "gmode":
			fmt.Fprintf(&b, "G-mode is %s\n", map[bool]string{true: "On", false: "Off"}[d.power == modeGMode])
		case "gettcc":
			fmt.Fprintf(&b, "Current TCC is %d (max 100)\n", d.tcc)
		case "settcc":
			d.tcc = atoi(val)
			fmt.Fprintf(&b, "Current TCC set to %d\n", d.tcc)
		case "unlock":
			d.power = 0
			b.WriteString("Unlocked.\n")
		case "setpower":
			d.power = d.order[atoi(val)]
			fmt.Fprintf(&b, "Power mode set to Level %d (%x)\n", d.power, d.power)
		case "setgmode":
			d.power = map[string]int{"1": modeGMode, "0": 0}[val]
			fmt.Fprintf(&b, "G-mode %s\n", val)
		case "setperf":
			fmt.Fprintf(&b, "CPU boost set to %s\n", val)
		case "setfans":
			for i, v := range strings.Split(val, ",") {
				d.boost[i] = atoi(v)
				fmt.Fprintf(&b, "Fan %s %d boost set: %s\n", kinds[i], i, v)
			}
		}
	}
	return b.String(), nil
}

func (d *demo) RGB(args ...string) (string, error) {
	if len(args) == 1 && args[0] == "status" {
		var b strings.Builder
		b.WriteString("Device #0 - Demo Keyboard, VID#1, PID#1, APIv5, 60 lights\n")
		for i := range 60 {
			fmt.Fprintf(&b, "  Light ID#%d - K%d\n", i, i+1)
		}
		return b.String() + "Done.", nil
	}
	return "Done.", nil
}

func (d *demo) Paint(Device, []KeyColor) error { return nil }

func (d *demo) Stream(Device) (func([]KeyColor) error, func(), error) {
	return func([]KeyColor) error { return nil }, func() {}, nil
}

func (d *demo) Dell() ([]Temp, error) {
	return parseDell([]byte{0x00, 66, 0, 0, 0, 0x91, 61, 0, 0, 0, 0xff, 30, 0, 0, 0, 0x11, 57, 0, 0, 0,
		0x52, 58, 0, 0, 0, 0x62, 59, 0, 0, 0, 0x83, 52, 0, 0, 0, 0xff})
}

// demoDrives are two drives that are not there. One is in use.
type demoDrives struct {
	mu      sync.Mutex
	drives  []Drive
	holders []Holder // of the first
	did     []string
}

func newDemoDrives() *demoDrives {
	const gb = 1 << 30
	return &demoDrives{
		drives: []Drive{
			{ID: "demo1", Name: "Kingston DataTraveler 3.0", Size: 62 * gb, Volumes: []Volume{{Mount: `E:\`, Label: "春日影", FS: "exFAT", Total: 62 * gb, Free: 21 * gb}}},
			{ID: "demo2", Name: "Samsung PSSD T7", Size: 1863 * gb, Volumes: []Volume{{Mount: `F:\`, Label: "备份", FS: "NTFS", Total: 1863 * gb, Free: 420 * gb}, {}}},
		},
		holders: []Holder{
			{PID: 7312, Name: "PortablePlayer.exe", Files: []string{`E:\播放器\PortablePlayer.exe`}, Loaded: true, HasWindow: true, CanKill: true},
			{PID: 4120, Name: "WINWORD.EXE", Files: []string{`E:\歌词\迷星叫.docx`, `E:\歌词\~$迷星叫.docx`}, Handles: 2, HasWindow: true, CanRelease: true, CanKill: true},
		},
	}
}

// note keeps what was asked, and holds d until the result is called.
func (d *demoDrives) note(what string) func() {
	d.mu.Lock()
	d.did = append(d.did, what)
	return d.mu.Unlock
}

func (d *demoDrives) drop(pid uint32) {
	d.holders = slices.DeleteFunc(slices.Clone(d.holders), func(h Holder) bool { return h.PID == pid })
}

func (d *demoDrives) List() []Drive {
	defer d.note("list")()
	return slices.Clone(d.drives)
}

func (d *demoDrives) Fingerprint() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return fmt.Sprint(len(d.drives))
}

func (d *demoDrives) Scan(v Drive) (ScanResult, error) {
	defer d.note("scan " + v.ID)()
	if v.ID == "demo1" {
		return ScanResult{Holders: slices.Clone(d.holders), Denied: 3}, nil
	}
	return ScanResult{}, nil
}

func (d *demoDrives) Release(_ Drive, h Holder) error {
	defer d.note("release " + h.Name)()
	d.drop(h.PID)
	return nil
}

func (d *demoDrives) Close(h Holder) error {
	defer d.note("close " + h.Name)()
	d.drop(h.PID)
	return nil
}

func (d *demoDrives) Kill(h Holder) error {
	defer d.note("kill " + h.Name)()
	d.drop(h.PID)
	return nil
}

func (d *demoDrives) Eject(v Drive) error {
	defer d.note("eject " + v.ID)()
	if v.ID == "demo1" && len(d.holders) > 0 {
		return errors.New("还有文件或程序正在使用它")
	}
	d.drives = slices.DeleteFunc(slices.Clone(d.drives), func(o Drive) bool { return o.ID == v.ID })
	return nil
}

func (d *demo) Power() Power {
	t := time.Since(d.start).Seconds()
	cpu, gpu := 48+22*math.Sin(t/7)+6*math.Sin(t/2), 62+30*math.Sin(t/13)
	return Power{CPU: &cpu, GPU: &gpu, GPULimit: 115,
		CPUMHz: 3900 + int(20*(cpu-48)), SmallMHz: 2900 + int(10*(cpu-48)), GPUMHz: 1700 + int(12*(gpu-62)), GPUTop: 3105,
		RAM: 14200 + int(20*cpu), RAMTotal: 32509, VRAM: 2100 + int(25*gpu), VRAMTotal: 8188}
}

func (d *demo) Rest() {}

type demoPlan struct{}

func (demoPlan) Cap(int) error { return nil }
