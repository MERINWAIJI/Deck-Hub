package main

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// tools is what the core drives: the real programs or the demo.
type tools interface {
	Fan(args ...string) (string, error)
	// Dell reads the temperatures that Dell's own interface has.
	Dell() ([]Temp, error)
	RGB(args ...string) (string, error)
	// Power reads the power now, and Rest ends that while nobody looks.
	Power() Power
	Rest()
	Paint(d Device, ks []KeyColor) error
	// Stream opens d to show frames of colors until it is closed.
	Stream(d Device) (paint func([]KeyColor) error, closeDev func(), err error)
}

// drives is where the USB drives are: this computer or the demo.
type drives interface {
	List() []Drive
	// Fingerprint changes when a drive comes or goes, and wakes none.
	Fingerprint() string
	Scan(d Drive) (ScanResult, error)
	Release(d Drive, h Holder) error
	Close(h Holder) error
	Kill(h Holder) error
	Eject(d Drive) error
}

const historyLen = 120

// patience is how long a keyboard gets before it is asked again.
var patience = 3 * time.Second

// core is the state behind the window, which comes and goes: it is made
// anew each time the user opens it.
type core struct {
	network   *netMonitor
	tools     tools
	disks     drives
	sounds    sounds
	boost     *booster
	starter   starter
	demo      bool
	limit     *limiter
	saveLimit func(watts int) error
	night     bool
	saveTabs  func([]string) error
	admin     bool
	host      string // the program with the window
	hostPID   int
	toolDir   string
	emit      func(event string, data any)
	save      func(savedLook) error

	away    atomic.Bool // the window is out of sight
	leaving atomic.Bool
	marks   atomic.Pointer[[]funcKey] // the keys to show white
	refresh chan struct{}

	fanWork   sync.Mutex // one change of the fans at a time
	lightWork sync.Mutex // one change of the lights at a time

	mu      sync.Mutex // for what follows
	snap    Snapshot
	fans    fanView
	order   []int // power modes by alienfan-cli's index
	history [][2]int
	watts   [][2]int // like history
	mhz     [][2]int
	held    [][2]int
	times   []int64 // when each was read, in Unix milliseconds
	peak    [2]float64
	tabs    []string // the window's pages as the user ordered them
	devices []Device
	lightEr string
	looks   map[int]look // what each device was last told to show
	last    *savedLook   // to show once the devices are known
	chosen  *savedLook   // what the window starts from
	again   func()       // shows the last look once more

	// stopFlow ends the band playing, if any, and heir starts what the
	// keyboard goes on with by itself after that (endFlow).
	flowMu   sync.Mutex
	stopFlow func()
	heir     []string
}

func newCore(t tools, d drives, s starter) *core {
	c := &core{tools: t, disks: d, starter: s, limit: &limiter{every: time.Second}, saveLimit: func(int) error { return nil }, saveTabs: func([]string) error { return nil }, refresh: make(chan struct{}, 1), looks: map[int]look{},
		snap: Snapshot{Power: -1}, emit: func(string, any) {}, save: func(savedLook) error { return nil }}
	c.away.Store(true)
	return c
}

func (c *core) canFan() bool { return c.demo || c.admin }

func (c *core) start() {
	if c.boost != nil {
		go c.boost.run()
	}
	go func() {
		// Right after the user logged in, a keyboard may not answer yet.
		for range 5 {
			c.loadDevices()
			c.mu.Lock()
			found := len(c.devices) > 0
			c.mu.Unlock()
			if found {
				return
			}
			time.Sleep(patience)
		}
	}()
	go func() {
		for {
			// In the tray, nobody reads the temperatures.
			if !c.away.Load() {
				c.poll()
			}
			select {
			case <-c.refresh:
			case <-time.After(2 * time.Second):
			}
		}
	}()
}

func (c *core) pollNow() {
	select {
	case c.refresh <- struct{}{}:
	default:
	}
}

// ---- fans ----

type modeView struct {
	Code int    `json:"code"`
	Name string `json:"name"`
}

// fanView is a reading of the fans as the window shows it.
type fanView struct {
	Ready    bool       `json:"ready"`
	Error    string     `json:"error"`
	Rivals   []string   `json:"rivals"`
	Fans     []Fan      `json:"fans"`
	First    []Temp     `json:"first"`
	Rest     []Temp     `json:"rest"`
	Power    modeView   `json:"power"`
	Modes    []modeView `json:"modes"`
	GMode    bool       `json:"gmode"`
	HasGMode bool       `json:"hasGMode"`
	HasTCC   bool       `json:"hasTCC"`
	TCC      int        `json:"tcc"`
	MaxTCC   int        `json:"maxTCC"`
	History  [][2]int   `json:"history"` // CPU and GPU, -1 for none
	Watts    Power      `json:"watts"`
	Peak     [2]float64 `json:"peak"`   // since the app started, or since it was reset
	Speeds   [][2]int   `json:"speeds"` // like History, in MHz
	Held     [][2]int   `json:"held"`   // memory and graphics memory in use, in percent
	Times    []int64    `json:"times"`  // when each of these was read, in Unix milliseconds
	Limit    limitView  `json:"limit"`
	Drawn    [][2]int   `json:"drawn"` // like History, in watts
}

func (c *core) poll() {
	var others []string
	if !c.demo {
		others = rivals()
	}
	var sn Snapshot
	var err error
	if c.canFan() {
		var out string
		if out, err = c.tools.Fan(pollArgs...); err == nil {
			sn, err = parseSnapshot(out)
		}
		if err == nil {
			sn.Dell, _ = c.tools.Dell() // other computers have none
			if !c.away.Load() {
				sn.Watts = c.tools.Power()
				if c.away.Load() { // closed meanwhile
					c.tools.Rest()
				}
			}
		}
	}
	c.mu.Lock()
	c.fans.Rivals = append([]string{}, others...)
	if c.canFan() {
		c.fans.Error = ""
		if err != nil {
			c.fans.Error = err.Error()
		} else {
			c.take(sn)
		}
	}
	c.fans.Limit = c.limit.view()
	v := c.fans
	c.mu.Unlock()
	c.emit("fans", v)
}

// take keeps a new reading. c.mu is held.
func (c *core) take(sn Snapshot) {
	if c.order == nil || len(c.order) != sn.Powers {
		c.order = nil
		if codes := c.knownCodes(); len(codes) == sn.Powers {
			c.order = codes
		}
	}
	c.snap = sn
	if len(sn.Temps) > 0 {
		p := [2]int{sn.Temps[0].Value, -1}
		if len(sn.Temps) > 1 {
			p[1] = sn.Temps[1].Value
		}
		h := append(slices.Clone(c.history), p)
		c.history = h[max(0, len(h)-historyLen):]
	}
	c.count(sn.Watts)
	v := fanView{Ready: true, Rivals: c.fans.Rivals, Fans: sn.Fans, Power: modeView{sn.Power, modeName(sn.Power)},
		GMode: sn.GMode, HasGMode: sn.HasGMode, HasTCC: sn.HasTCC, TCC: sn.TCC, MaxTCC: sn.MaxTCC, History: c.history}
	v.First, v.Rest = sn.sensors()
	v.Watts, v.Peak, v.Drawn, v.Speeds, v.Held, v.Times = sn.Watts, c.peak, c.watts, c.mhz, c.held, c.times
	for _, code := range slices.Sorted(slices.Values(c.order)) {
		if code != modeManual { // chosen by applying a boost
			v.Modes = append(v.Modes, modeView{code, modeName(code)})
		}
	}
	c.fans = v
}

// count keeps the power for the chart and its peaks. c.mu is held.
func (c *core) count(w Power) {
	p := [2]int{-1, -1}
	for i, v := range []*float64{w.CPU, w.GPU} {
		if v != nil {
			p[i] = int(*v + 0.5)
			c.peak[i] = max(c.peak[i], *v)
		}
	}
	h := append(slices.Clone(c.watts), p)
	c.watts = h[max(0, len(h)-historyLen):]
	s := [2]int{-1, -1}
	for i, v := range []int{w.CPUMHz, w.GPUMHz} {
		if v > 0 {
			s[i] = v
		}
	}
	m := append(slices.Clone(c.mhz), s)
	c.mhz = m[max(0, len(m)-historyLen):]
	u := [2]int{-1, -1}
	for i, v := range [][2]int{{w.RAM, w.RAMTotal}, {w.VRAM, w.VRAMTotal}} {
		if v[1] > 0 {
			u[i] = (100*v[0] + v[1]/2) / v[1]
		}
	}
	b := append(slices.Clone(c.held), u)
	c.held = b[max(0, len(b)-historyLen):]
	t := append(slices.Clone(c.times), time.Now().UnixMilli())
	c.times = t[max(0, len(t)-historyLen):]
}

// resetPeak has the peaks start over from the power now.
func (c *core) resetPeak() {
	c.mu.Lock()
	c.peak = [2]float64{}
	c.mu.Unlock()
	c.pollNow()
}

func (c *core) knownCodes() []int {
	if d, ok := c.tools.(*demo); ok {
		return slices.Clone(d.order)
	}
	return powerCodes()
}

// onFans changes the fans and has them read again.
func (c *core) onFans(work func(sn Snapshot) error) error {
	if !c.canFan() {
		return errors.New("需要管理员权限")
	}
	c.fanWork.Lock()
	defer c.fanWork.Unlock()
	c.mu.Lock()
	sn := c.snap
	c.mu.Unlock()
	defer c.pollNow()
	return work(sn)
}

func (c *core) setMode(code int) error {
	return c.onFans(func(sn Snapshot) error {
		if sn.GMode {
			if _, err := c.tools.Fan("setgmode=0"); err != nil {
				return err
			}
		}
		c.mu.Lock()
		order := slices.Clone(c.order)
		c.mu.Unlock()
		err := setPower(c.tools.Fan, order, code)
		c.mu.Lock()
		c.order = order // it may have learned
		c.mu.Unlock()
		return err
	})
}

// setGMode turns G-mode on or off. Off returns to balanced: alienfan-cli
// alone would leave the machine in manual mode, without a fan curve.
func (c *core) setGMode(on bool) error {
	if !on {
		return c.setMode(modeBalanced)
	}
	return c.onFans(func(Snapshot) error {
		_, err := c.tools.Fan("setgmode=1")
		return err
	})
}

// setBoosts sets the fans by hand, which only the manual mode allows.
func (c *core) setBoosts(boosts []int) error {
	return c.onFans(func(sn Snapshot) error {
		if len(boosts) == 0 || len(boosts) != len(sn.Fans) {
			return errors.New("风扇数量对不上，请稍后再试")
		}
		var vals []string
		for _, b := range boosts {
			vals = append(vals, strconv.Itoa(max(0, min(b, 100))))
		}
		args := []string{"unlock", "setfans=" + strings.Join(vals, ",")}
		if sn.GMode {
			args = append([]string{"setgmode=0"}, args...)
		}
		out, err := c.tools.Fan(args...)
		if err != nil {
			return err
		}
		if n := strings.Count(out, "boost set"); n != len(vals) {
			return fmt.Errorf("只有 %d/%d 个风扇接受了设置", n, len(vals))
		}
		return nil
	})
}

func (c *core) setTCC(v int) error {
	return c.onFans(func(sn Snapshot) error {
		if !sn.HasTCC || v > sn.MaxTCC || v < sn.MaxTCC-15 {
			return errors.New("硬件不支持这个数值")
		}
		out, err := c.tools.Fan("settcc=" + strconv.Itoa(v))
		if err == nil && !strings.Contains(out, "TCC set to") {
			err = errors.New("硬件不支持这个数值：" + lastLine(out))
		}
		return err
	})
}

// setPerf sets the CPU's boost, on mains and on battery, by alienfan-cli's
// numbers.
func (c *core) setPerf(ac, dc int) error {
	if min(ac, dc) < 0 || max(ac, dc) > 4 {
		return errors.New("没有这个策略")
	}
	return c.onFans(func(Snapshot) error {
		_, err := c.tools.Fan(fmt.Sprintf("setperf=%d,%d", ac, dc))
		return err
	})
}

// ---- lights ----

// look is what a device shows: an effect of the hardware, by the commands
// that start it, a band of colors in motion, or the colors of its keys.
type look struct {
	args    []string
	keys    []KeyColor
	flow    Flow     // without a band for none
	heir    []string // the commands for what follows the band
	effect  bool     // of the hardware
	cover   Flow     // drawn in place of the effect while a key is white
	covered bool     // and it is
	saved   savedLook
}

// savedLook is what a device was last told to show, as it was chosen, so
// that it can be shown again after a start.
type savedLook struct {
	Device string      `json:"device"`
	Effect string      `json:"effect,omitempty"` // none for painted keys
	Speed  int         `json:"speed"`
	Color  RGB         `json:"color"`
	Second RGB         `json:"second"`
	Keys   map[int]RGB `json:"keys,omitempty"`
	Bright *int        `json:"bright,omitempty"` // once it was set here
}

// key tells d from other models, also when the devices change their order.
func (d Device) key() string { return fmt.Sprintf("%04x:%04x", d.VID, d.PID) }

type effectView struct {
	Name   string `json:"name"`
	Colors int    `json:"colors"`
	Heir   string `json:"heir"`
	Ours   bool   `json:"ours"` // played by this app
}

type deviceView struct {
	Device
	Key     string       `json:"key"`
	Effects []effectView `json:"effects"`
	Shown   bool         `json:"shown"` // it was told what to show
}

type lightView struct {
	Error   string       `json:"error"`
	Devices []deviceView `json:"devices"`
	Chosen  *savedLook   `json:"chosen"`
}

func (c *core) lights() lightView {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := lightView{Error: c.lightEr, Devices: []deviceView{}, Chosen: c.chosen}
	for _, d := range c.devices {
		_, shown := c.looks[d.Index]
		dv := deviceView{Device: d, Key: d.key(), Effects: []effectView{}, Shown: shown}
		for _, e := range effectsOf(d) {
			dv.Effects = append(dv.Effects, effectView{e.Name, e.Colors, e.heir, e.band != nil})
		}
		v.Devices = append(v.Devices, dv)
	}
	return v
}

func (c *core) loadDevices() {
	c.lightWork.Lock()
	defer c.lightWork.Unlock()
	out, err := c.tools.RGB("status")
	ds := parseDevices(out)
	if !c.demo {
		loadKeyMaps(ds, c.toolDir)
	} else if len(ds) > 0 {
		ds[0].Cols, ds[0].Rows = 15, 4
		for i := range ds[0].Lights {
			ds[0].Lights[i].Cells = []int{i}
		}
	}
	c.mu.Lock()
	c.devices, c.lightEr = ds, ""
	switch {
	case err != nil:
		c.lightEr = err.Error()
	case len(ds) == 0:
		c.lightEr = "没有找到灯光设备"
	}
	last := c.last
	if len(ds) > 0 {
		c.last = nil
	}
	c.mu.Unlock()
	if last != nil && len(ds) > 0 {
		if d, l, ok := lookFrom(ds, *last); ok {
			c.showAgain(d, l)
		}
	}
	c.emit("lights", c.lights())
}

// lookFrom makes the look m describes, for the device of ds it was for.
// What this version or keyboard does not have is no look.
func lookFrom(ds []Device, m savedLook) (d Device, l look, ok bool) {
	i := slices.IndexFunc(ds, func(d Device) bool { return d.key() == m.Device })
	if i < 0 {
		return
	}
	d, l.saved = ds[i], m
	l.saved.Speed = max(1, min(m.Speed, 5))
	if m.Bright != nil {
		b := max(0, min(*m.Bright, 255))
		l.saved.Bright = &b
	}
	if m.Effect == "" {
		l.keys = keyColors(d, m.Keys)
		return d, l, len(l.keys) > 0
	}
	l.saved.Keys = nil
	e, found := effectNamed(d, m.Effect)
	if !found {
		return d, l, false
	}
	if e.band != nil {
		l.flow = Flow{band: e.band(m.Color, m.Second), period: flowPeriod(l.saved.Speed)}
		if next, ok := effectNamed(d, e.heir); ok {
			l.heir = effectArgs(d, next, l.saved.Speed, m.Color, m.Second)
		}
	} else {
		l.args, l.effect = effectArgs(d, e, l.saved.Speed, m.Color, m.Second), true
		l.cover = standIn(e, l.saved.Speed, m.Color, m.Second)
	}
	return d, l, true
}

// show has a device show m and, once that worked, keeps it.
func (c *core) show(m savedLook) error {
	c.lightWork.Lock()
	defer c.lightWork.Unlock()
	c.mu.Lock()
	d, l, ok := lookFrom(c.devices, m)
	if was, known := c.looks[d.Index]; ok && known && l.saved.Bright == nil {
		l.saved.Bright = was.saved.Bright
	}
	c.mu.Unlock()
	if !ok {
		return errors.New("这个设备放不了所选的灯光")
	}
	return c.showAndSave(d, l)
}

// setBright sets the brightness and shows the last look again, as some
// devices go dark until then.
func (c *core) setBright(key string, bright int) error {
	c.lightWork.Lock()
	defer c.lightWork.Unlock()
	bright = max(0, min(bright, 255))
	c.mu.Lock()
	var d Device
	var l look
	ok := false
	if i := slices.IndexFunc(c.devices, func(d Device) bool { return d.key() == key }); i >= 0 {
		d = c.devices[i]
		l, ok = c.looks[d.Index]
	}
	c.mu.Unlock()
	if !ok {
		return errors.New("先写入颜色或启用动效，才能调亮度")
	}
	l.saved.Bright = &bright
	return c.showAndSave(d, l, dim(d, bright))
}

func (c *core) showAndSave(d Device, l look, before ...string) error {
	if err := c.send(d, l, before...); err != nil {
		return err
	}
	c.emit("lights", c.lights())
	if err := c.save(l.saved); err != nil {
		return fmt.Errorf("灯光已生效，但没能记住：%w", err)
	}
	return nil
}

// showAgain sends d the look and brightness it had before the computer
// started or slept, as it may have lost them. It may not answer at once.
// c.lightWork is held.
func (c *core) showAgain(d Device, l look) (err error) {
	var before []string
	if b := l.saved.Bright; b != nil {
		before = append(before, dim(d, *b))
	}
	for try := range 5 {
		if try > 0 {
			time.Sleep(patience)
		}
		if err = c.send(d, l, before...); err == nil {
			return nil
		}
	}
	return err
}

// wake shows the last look again after the computer slept.
func (c *core) wake() {
	time.Sleep(patience) // the keyboard needs a moment to come back
	c.lightWork.Lock()
	defer c.lightWork.Unlock()
	c.mu.Lock()
	again := c.again
	if again != nil {
		c.looks = map[int]look{} // it may show anything now
	}
	c.mu.Unlock()
	if again != nil {
		again()
		c.emit("lights", c.lights())
	}
}

// send shows l on d, after the commands before. c.lightWork is held.
func (c *core) send(d Device, l look, before ...string) error {
	marks := c.marksOn(d)
	l.covered = l.effect && len(marks) > 0 && !l.cover.none() && d.Cols > 0
	c.mu.Lock()
	was, known := c.looks[d.Index]
	c.mu.Unlock()
	if d.API == 5 && (!l.effect || l.covered) && (!known || was.effect && !was.covered) {
		// An effect of the keyboard has to end before colors show. It
		// outlives the app that started it, so the first look ends one too.
		before = append([]string{fmt.Sprintf("setglobal=%d,0,1", d.Index)}, before...)
	}
	c.endFlow()
	args, flow, heir := slices.Clone(before), l.flow, l.heir
	if l.covered {
		flow, heir = l.cover, l.args
	} else {
		args = append(args, l.args...)
	}
	if len(args) > 0 {
		if err := c.rgb(args); err != nil {
			return err
		}
	}
	if len(l.keys) > 0 {
		if err := c.tools.Paint(d, withMarks(l.keys, marks)); err != nil {
			return err
		}
	}
	if !flow.none() {
		stop, err := startFlow(c.tools, d, flow, c.marksOn)
		if err != nil {
			return err
		}
		c.flowMu.Lock()
		c.stopFlow, c.heir = stop, heir
		c.flowMu.Unlock()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.looks = maps.Clone(c.looks)
	c.looks[d.Index] = l
	saved := l.saved
	c.chosen = &saved
	c.again = func() { c.showAgain(d, l) }
	return nil
}

// endFlow ends the band playing, if any, after its last frame, and
// returns what starts the keyboard's own effect in its place.
func (c *core) endFlow() (heir []string) {
	c.flowMu.Lock()
	defer c.flowMu.Unlock()
	if c.stopFlow != nil {
		c.stopFlow()
		heir = c.heir
		c.stopFlow, c.heir = nil, nil
	}
	return heir
}

// leaveLimit is how long the keyboard gets to take over from the app.
var leaveLimit = 5 * time.Second

// leave is for when the app quits. A band would stop with the app that
// plays it, so the keyboard goes on with an effect of its own.
func (c *core) leave() {
	if c.network != nil {
		c.network.quit()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if c.boost != nil {
			c.boost.Leave()
		}
		if c.limit.plan != nil {
			c.limit.Set(0)
		}
		c.leaving.Store(true)
		c.mark(nil)
		if heir := c.endFlow(); heir != nil {
			c.rgb(heir)
		}
	}()
	select {
	case <-done:
	case <-time.After(leaveLimit):
	}
}

func dim(d Device, bright int) string { return fmt.Sprintf("setdim=%d,%d", d.Index, bright) }

func (c *core) rgb(args []string) error {
	out, err := c.tools.RGB(args...)
	if err == nil && !strings.Contains(out, "Done.") {
		err = errors.New("灯光工具没有完成：" + lastLine(out))
	}
	return err
}

// ---- start at login ----

func (c *core) setLogin(want loginState) (loginState, error) {
	want.Admin = want.Admin && want.On
	err := c.starter.Set(want)
	now := c.starter.State()
	if err == nil && now != want {
		err = errors.New("Windows 没有接受这项改动")
	}
	return now, err
}
