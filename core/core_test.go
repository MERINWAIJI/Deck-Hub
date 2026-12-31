package main

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

const fanOut = `AlienFan-CLI v9.6.0.1
Supported hardware (3) detected, 2 fans, 3 sensors, 5 power states, G-Mode, TCC.
Fan CPU 0 RPM: 2300
Fan GPU 1 RPM: 0
Fan CPU 0 Percent: 44
Fan GPU 1 Percent: 0
Fan CPU 0 boost: 12
Fan GPU 1 boost: 0
CPU Internal Thermistor: 71
SSD: disk 1: 40
Power mode: Level 163 (a3)
G-mode is Off
Current TCC is 97 (max 100)
`

func TestParseSnapshot(t *testing.T) {
	sn, err := parseSnapshot(strings.ReplaceAll(fanOut, "\n", "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sn.Fans, []Fan{{0, "CPU", 2300, 44, 12}, {1, "GPU", 0, 0, 0}}) {
		t.Errorf("fans %+v", sn.Fans)
	}
	if !slices.Equal(sn.Temps, []Temp{{"CPU Internal Thermistor", 71}, {"SSD: disk 1", 40}}) {
		t.Errorf("temps %+v", sn.Temps)
	}
	if sn.Power != 0xa3 || sn.GMode || !sn.HasGMode || sn.TCC != 97 || sn.MaxTCC != 100 || sn.Powers != 5 {
		t.Errorf("snapshot %+v", sn)
	}
	if _, err := parseSnapshot("Hardware not compatible.\n"); err == nil {
		t.Error("unsupported hardware gave no error")
	}
}

// The order of the modes is a guess: a wrong one is corrected.
func TestSetPowerLearnsOrder(t *testing.T) {
	real := []int{0, 0xa3, 0xa0, 0xa1}
	order := []int{0, 0xa0, 0xa1, 0xa3}
	now := 0
	run := func(args ...string) (string, error) {
		now = real[atoi(strings.TrimPrefix(args[0], "setpower="))]
		return fmt.Sprintf("Power mode set to Level %d (%x)\n", now, now), nil
	}
	for _, want := range []int{0xa0, 0xa1, 0xa3} {
		if err := setPower(run, order, want); err != nil || now != want {
			t.Errorf("asked %x, got %x, %v", want, now, err)
		}
	}
}

const mapCSV = "'3','Other'\r\n'2','0','20','8','Main'\r\n'0','1','2','X'\r\n'1','9','0','Z','0','0'\r\n" +
	"'3','DELL-G16 7630'\r\n'2','0','16','6','Main'\r\n'0','3426','52412','DELL Technologies Keyboard'\r\n" +
	"'1','0','1769472','ESC','0','0'\r\n'1','34','524288','BACKSPACE','0','29','0','30'\r\n'1','35','524288','BACKSPACE'\r\n" +
	"'3','Next',,,,\r\n'2','0','20','8','K',,,\r\n'0','3426','52412','Again'\r\n'1','77','0','No','0','1'\r\n"

func TestLights(t *testing.T) {
	ds := parseDevices("Dell API not found, 1 low-level devices found.\r\nDevice #0 - DELL Technologies Keyboard, VID#3426, PID#52412, APIv5, 0 lights\r\nDone.")
	if len(ds) != 1 || ds[0].API != 5 {
		t.Fatalf("devices %+v", ds)
	}
	d := ds[0]
	addKeyMap(&d, mapCSV)
	if len(d.Lights) != 2 || !slices.Equal(d.Lights[1].Also, []int{35}) || d.Cols != 16 || d.Rows != 6 || !slices.Equal(d.Lights[1].Cells, []int{29, 30}) {
		t.Errorf("key map %+v", d)
	}
	ks := keyColors(d, map[int]RGB{34: RGB{1, 2, 3}})
	if got := colorArgs(d, ks); !slices.Equal(got, []string{"setone=0,34,1,2,3", "setone=0,35,1,2,3"}) {
		t.Error(got)
	}
	// Seen on a G16 7630: 0,0,255 lights up red, and 250 is slower than 50.
	for _, c := range []struct {
		colors, speed int
		want          []string
	}{
		{0, 5, []string{"settempo=50", "setglobal=0,3,1"}},
		{1, 1, []string{"settempo=250", "setglobal=0,3,1,0,0,255"}},
		{2, 3, []string{"settempo=150", "setglobal=0,3,1,0,0,255,3,2,1"}},
	} {
		if e := effectArgs(d, Effect{Type: 3, Colors: c.colors}, c.speed, RGB{255, 0, 0}, RGB{1, 2, 3}); !slices.Equal(e, c.want) {
			t.Errorf("%d colors, speed %d: %v", c.colors, c.speed, e)
		}
	}
	d.Cols = 0
	for _, e := range effectsOf(d) {
		if e.band != nil {
			t.Errorf("%s without a key map", e.Name)
		}
	}
}

// spy records what the app would run.
type spy struct {
	*demo
	calls chan string
}

func (r spy) RGB(args ...string) (string, error) {
	r.calls <- strings.Join(args, " ")
	if args[0] == "status" {
		return r.demo.RGB(args...)
	}
	return "Done.", nil
}
func (r spy) Fan(args ...string) (string, error) {
	r.calls <- strings.Join(args, " ")
	return r.demo.Fan(args...)
}

func (r spy) Paint(d Device, ks []KeyColor) error {
	r.calls <- fmt.Sprintf("paint %x", ks)
	return nil
}

func TestV5Packets(t *testing.T) {
	var ks []KeyColor
	for i := range 16 {
		ks = append(ks, KeyColor{i, 1, 2, 3})
	}
	ps := v5Packets(ks, 64)
	if len(ps) != 4 {
		t.Fatalf("%d packets", len(ps))
	}
	if !slices.Equal(ps[0][:8], []byte{0xcc, 0x8c, 2, 0, 1, 1, 2, 3}) || !slices.Equal(ps[0][60:], []byte{15, 1, 2, 3}) ||
		!slices.Equal(ps[1][:9], []byte{0xcc, 0x8c, 2, 0, 16, 1, 2, 3, 0}) || ps[2][2] != 0x13 || ps[3][1] != 0x8b {
		t.Errorf("% x", ps)
	}
}

func TestFlowMovesLeft(t *testing.T) {
	d := Device{Cols: 4, Rows: 1}
	for i := range 4 {
		d.Lights = append(d.Lights, Light{ID: i, Cells: []int{i}})
	}
	d.Lights[3].Also = []int{9}
	f := Flow{band: duoBand(RGB{255, 0, 0}, RGB{0, 0, 255}), period: 4 * time.Second}
	before, after := f.colors(d, 0), f.colors(d, time.Second)
	if len(before) != 5 || before[0] != (KeyColor{0, 255, 0, 0}) || before[2] != (KeyColor{2, 0, 0, 255}) || before[4].R != before[3].R {
		t.Fatal(before)
	}
	// A quarter of the period later each key has its right neighbor's color.
	for i := range 3 {
		b, a := before[i+1], after[i]
		if a.R != b.R || a.G != b.G || a.B != b.B {
			t.Errorf("key %d is %v, its right neighbor was %v", i, a, b)
		}
	}
	if again := f.colors(d, 4*time.Second); !slices.Equal(again, before) {
		t.Errorf("it jumps when it starts over: %v, was %v", again, before)
	}
}

func TestTaskXML(t *testing.T) {
	x := taskXML(`C:\Tom & Jerry\Alien Deck.exe`, "S-1-5-21-1-2-3-1001")
	var task struct {
		User    string `xml:"Triggers>LogonTrigger>UserId"`
		Level   string `xml:"Principals>Principal>RunLevel"`
		Command string `xml:"Actions>Exec>Command"`
		Args    string `xml:"Actions>Exec>Arguments"`
	}
	d := xml.NewDecoder(strings.NewReader(x))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	if err := d.Decode(&task); err != nil {
		t.Fatal(err)
	}
	if task.User != "S-1-5-21-1-2-3-1001" || task.Level != "HighestAvailable" || task.Command != `C:\Tom & Jerry\Alien Deck.exe` || task.Args != "--tray" {
		t.Errorf("%+v", task)
	}
}

func TestSensors(t *testing.T) {
	sn := Snapshot{Temps: []Temp{{"CPU Internal Thermistor", 82}, {"GPU Internal Thermistor", 62}, {"ESIF sensor 0", 91}, {"ESIF sensor 4", 30},
		{"SSD sensor 0", 0}, {"SSD sensor 1", 44}, {"Motherboard Thermistor", 46}, {"Sensor #3", -1}, {"SSD: disk 1", 40}}}
	check := func(want ...Temp) {
		t.Helper()
		first, rest := sn.sensors()
		if want := []Temp{{"CPU（处理器）", 82}, {"GPU（显卡）", 62}}; !slices.Equal(first, want) {
			t.Errorf("first %v, want %v", first, want)
		}
		if !slices.Equal(rest, want) {
			t.Errorf("the rest: %v, want %v", rest, want)
		}
	}
	check(Temp{"主板传感器 1", 91}, Temp{"主板传感器 2", 30}, Temp{"硬盘", 44}, Temp{"主板", 46}, Temp{"SSD: disk 1", 40})
}

func TestDell(t *testing.T) {
	// As a G16 7630 answered, but for the fields that are not used.
	g16 := []byte{0x00, 87, 0, 0, 0, 0x91, 77, 0, 0, 0, 0xff, 30, 0, 0, 0, 0x11, 72, 0, 0, 0, 0x52, 66, 0, 0, 0, 0x62, 70, 0, 0, 0, 0x83, 62, 0, 0, 0, 0xff}
	for _, c := range []struct {
		raw  []byte
		want []Temp
	}{
		{g16, []Temp{{"显存", 77}, {"电池", 30}, {"CPU 供电", 66}, {"显卡供电", 70}, {"机内环境", 62}}},
		{[]byte{0x00, 50, 0, 0, 0, 0x52, 41, 0, 0, 0, 0x99, 0xfe, 0, 0, 0, 0xff}, []Temp{{"内存条", 41}, {"未知传感器", -2}}},
		{[]byte{0xff}, nil},
	} {
		if got, err := parseDell(c.raw); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("% x: %v, error %v; want %v", c.raw, got, err, c.want)
		}
	}
	for _, raw := range [][]byte{nil, g16[:35], g16[:31], {0x00, 50, 0, 0, 0, 0}} {
		if got, err := parseDell(raw); err == nil {
			t.Errorf("% x: %v, want an error", raw, got)
		}
	}
	sn := Snapshot{Temps: []Temp{{"CPU Internal Thermistor", 87}, {"ESIF sensor 0", 90}, {"SSD sensor 1", 44}}, Dell: []Temp{{"显存", 77}, {"电池", 0}}}
	if _, rest := sn.sensors(); !slices.Equal(rest, []Temp{{"硬盘", 44}, {"显存", 77}}) {
		t.Errorf("with names from Dell: %v", rest)
	}
}

func testCore(t *testing.T) (*core, spy) {
	t.Helper()
	r := spy{newDemo(), make(chan string, 50)}
	c := newCore(r, newDemoDrives(), &demoStarter{})
	c.demo = true
	patience = time.Millisecond
	c.poll()
	c.loadDevices()
	r.take()
	return c, r
}

func (r spy) take() (calls []string) {
	for {
		select {
		case s := <-r.calls:
			calls = append(calls, s)
		default:
			return
		}
	}
}

func (r spy) want(t *testing.T, want ...string) {
	t.Helper()
	if got := r.take(); !slices.Equal(got, want) {
		t.Errorf("ran %q, want %q", got, want)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestFans(t *testing.T) {
	c, r := testCore(t)
	if v := c.fans; !v.Ready || len(v.Fans) != 2 || len(v.First) != 2 || len(v.Modes) != 4 || len(v.History) != 1 || v.Power.Name != "均衡" {
		t.Errorf("view %+v", v)
	}
	must(t, c.setBoosts([]int{30, 140}))
	r.want(t, "unlock setfans=30,100")
	if c.setBoosts([]int{1}) == nil || c.setBoosts(nil) == nil || c.setTCC(20) == nil || c.setTCC(101) == nil || c.setPerf(0, 5) == nil {
		t.Error("took values that make no sense")
	}
	r.want(t)
	must(t, c.setGMode(true))
	c.poll()
	r.take()
	// G-mode off never leaves the fans in manual mode.
	must(t, c.setGMode(false))
	r.want(t, "setgmode=0", "setpower=1")
	c.demo = false
	if c.setMode(modeBalanced) == nil {
		t.Error("changed the fans without administrator rights")
	}
	r.want(t)
}

func TestShow(t *testing.T) {
	c, r := testCore(t)
	var saved savedLook
	c.save = func(l savedLook) error { saved = l; return nil }
	key := c.devices[0].key()
	red, blue := RGB{255}, RGB{0, 0, 255}
	if c.setBright(key, 9) == nil {
		t.Error("brightness before any look")
	}
	// The first colors end an effect the keyboard may play by itself.
	must(t, c.show(savedLook{Device: key, Speed: 3, Keys: map[int]RGB{0: red}}))
	r.want(t, "setglobal=0,0,1", "paint [{0 ff 0 0}]")
	must(t, c.show(savedLook{Device: key, Effect: "彩虹循环", Speed: 3}))
	r.want(t, "settempo=150 setglobal=0,14,1")
	must(t, c.setBright(key, 100))
	r.want(t, "setdim=0,100 settempo=150 setglobal=0,14,1")
	must(t, c.show(savedLook{Device: key, Effect: "双色波浪", Speed: 3, Color: red, Second: blue}))
	r.want(t, "setglobal=0,0,1")
	if saved.Effect != "双色波浪" || saved.Bright == nil || *saved.Bright != 100 || c.stopFlow == nil {
		t.Errorf("saved %+v", saved)
	}
	// After sleep all of it is sent again, and at the end the keyboard goes on.
	c.wake()
	r.want(t, "setglobal=0,0,1 setdim=0,100")
	c.leave()
	r.want(t, "settempo=150 setglobal=0,3,1,0,0,255")
	if c.stopFlow != nil {
		t.Error("the band still plays")
	}
	if c.show(savedLook{Device: "0:0", Effect: "呼吸"}) == nil || c.show(savedLook{Device: key, Effect: "?"}) == nil || c.show(savedLook{Device: key}) == nil {
		t.Error("showed what is not there")
	}
	r.want(t)
	// What was saved comes back at the next start, as JSON keeps it.
	b, _ := json.Marshal(saved)
	c2, r2 := testCore(t)
	c2.looks = map[int]look{}
	c2.last = new(savedLook)
	must(t, json.Unmarshal(b, c2.last))
	c2.loadDevices()
	r2.want(t, "status", "setglobal=0,0,1 setdim=0,100")
	if v := c2.lights(); !v.Devices[0].Shown || v.Chosen.Effect != "双色波浪" {
		t.Errorf("lights %+v", v)
	}
	c2.leave()
}

func TestServe(t *testing.T) {
	in, ask := io.Pipe()
	answers, out := io.Pipe()
	c := newCore(newDemo(), newDemoDrives(), &demoStarter{})
	c.demo = true
	done := make(chan bool)
	go func() { c.serve(in, out); out.Close(); close(done) }()
	got, events := map[int]reply{}, map[string]bool{}
	go func() {
		for _, q := range []string{`{"id":1,"method":"info"}`, "junk", `{"id":2,"method":"nope"}`, `{"id":3,"method":"drives"}`,
			`{"id":4,"method":"scan","params":{"drive":{"id":"demo1"}}}`, `{"id":5,"method":"eject","params":{"drive":{"id":"demo1"}}}`,
			`{"id":6,"method":"setLogin","params":{"login":{"on":true,"admin":true}}}`, `{"id":7,"method":"away","params":{"on":false}}`} {
			io.WriteString(ask, q+"\n")
		}
	}()
	dec := json.NewDecoder(answers)
	for len(got) < 7 || !events["fans"] || !events["lights"] {
		var r reply
		must(t, dec.Decode(&r))
		if r.Event != "" {
			events[r.Event] = true
		} else {
			got[r.ID] = r
		}
	}
	go io.Copy(io.Discard, answers)
	io.WriteString(ask, `{"id":8,"method":"leave"}`+"\n")
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("did not leave")
	}
	if got[2].Error == "" || got[5].Error == "" || got[6].Error != "" || fmt.Sprint(got[6].Result) != "map[admin:true on:true]" {
		t.Errorf("answers %+v", got)
	}
	if s := fmt.Sprint(got[4].Result); !strings.Contains(s, "WINWORD.EXE") || !strings.Contains(s, "canRelease:true") {
		t.Error(s)
	}
}

// A scan runs in another process, which ends with whatever hangs in it.
func TestWorker(t *testing.T) {
	var res ScanResult
	if err := callWorker(&res, "scan", "no such drive"); err == nil || !strings.Contains(err.Error(), errDeviceGone.Error()) {
		t.Error(err)
	}
}
