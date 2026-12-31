// deck-core does the work of Deck Hub: fans, lights and USB drives. The
// window's program starts it and talks to it in lines of JSON: requests
// on its input, answers and events on its output. When the input ends,
// so does it.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var user32 = windows.NewLazySystemDLL("user32.dll")

type request struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type reply struct {
	ID     int    `json:"id,omitempty"`
	Result any    `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
	Event  string `json:"event,omitempty"`
	Data   any    `json:"data,omitempty"`
}

// params are those of all methods.
type params struct {
	Rule   netRule    `json:"rule"`
	On     bool       `json:"on"`
	Code   int        `json:"code"`
	Value  int        `json:"value"`
	AC     int        `json:"ac"`
	DC     int        `json:"dc"`
	Boosts []int      `json:"boosts"`
	Look   savedLook  `json:"look"`
	Device string     `json:"device"`
	Drive  Drive      `json:"drive"`
	Holder Holder     `json:"holder"`
	Login  loginState `json:"login"`
	ID     string     `json:"id"`
	Tabs   []string   `json:"tabs"`
}

func (c *core) handle(method string, p params) (any, error) {
	switch method {
	case "network":
		return c.network.view(p.ID), nil
	case "networkHistory":
		return nil, c.network.setHistory(p.On)
	case "enableNetwork":
		return nil, c.network.enable(p.On)
	case "netRule":
		return nil, c.network.set(p.ID, p.Rule)
	case "info":
		c.mu.Lock()
		defer c.mu.Unlock()
		return map[string]any{"admin": c.admin, "demo": c.demo, "canFan": c.canFan(), "tabs": c.tabs, "night": c.night}, nil
	case "setNight":
		c.mu.Lock()
		defer c.mu.Unlock()
		if !c.demo {
			if err := changeConfig(func(cfg *config) { cfg.Night = p.On }); err != nil {
				return nil, err
			}
		}
		c.night = p.On
		return nil, nil
	case "setTabs":
		c.mu.Lock()
		defer c.mu.Unlock()
		c.tabs = p.Tabs
		return nil, c.saveTabs(p.Tabs)
	case "login":
		return c.starter.State(), nil
	case "setLogin":
		return c.setLogin(p.Login)
	case "elevate":
		return nil, relaunchAsAdmin(c.host, c.hostPID)
	case "away":
		c.away.Store(p.On)
		if p.On {
			c.tools.Rest()
		} else {
			c.pollNow()
		}
		return nil, nil
	case "fans":
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.fans, nil
	case "setMode":
		return nil, c.setMode(p.Code)
	case "setGMode":
		return nil, c.setGMode(p.On)
	case "setBoosts":
		return nil, c.setBoosts(p.Boosts)
	case "setLimit":
		return nil, c.setLimit(p.Value)
	case "resetPeak":
		c.resetPeak()
		return nil, nil
	case "setTCC":
		return nil, c.setTCC(p.Value)
	case "setPerf":
		return nil, c.setPerf(p.AC, p.DC)
	case "lights":
		return c.lights(), nil
	case "findLights":
		c.loadDevices()
		return nil, nil
	case "show":
		return nil, c.show(p.Look)
	case "setBright":
		return nil, c.setBright(p.Device, p.Value)
	case "drives":
		ds := c.disks.List()
		if ds == nil {
			ds = []Drive{}
		}
		return ds, nil
	case "fingerprint":
		return c.disks.Fingerprint(), nil
	case "scan":
		res, err := c.disks.Scan(p.Drive)
		if res.Holders == nil {
			res.Holders = []Holder{}
		}
		return res, err
	case "release":
		return nil, c.disks.Release(p.Drive, p.Holder)
	case "close":
		return nil, c.disks.Close(p.Holder)
	case "kill":
		return nil, c.disks.Kill(p.Holder)
	case "eject":
		return nil, c.disks.Eject(p.Drive)
	case "sound":
		return c.boost.View()
	case "useDevice":
		return nil, c.sounds.Use(p.ID)
	case "setVolume":
		return nil, c.sounds.SetVolume(p.ID, p.Value)
	case "setMuted":
		return nil, c.sounds.Mute(p.ID, p.On)
	case "setAppVolume":
		return nil, c.boost.SetAppVolume(p.ID, p.Value)
	case "setAppMuted":
		return nil, c.sounds.MuteApp(p.ID, p.On)
	}
	return nil, errors.New("未知操作")
}

func (c *core) answer(q request) reply {
	var p params
	if len(q.Params) > 0 {
		if err := json.Unmarshal(q.Params, &p); err != nil {
			return reply{ID: q.ID, Error: err.Error()}
		}
	}
	res, err := c.handle(q.Method, p)
	r := reply{ID: q.ID, Result: res}
	if err != nil {
		r.Error = err.Error()
	}
	return r
}

// serve answers the requests on in, each as soon as it is done, until in
// ends or asks to leave.
func (c *core) serve(in io.Reader, out io.Writer) {
	var mu sync.Mutex
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	write := func(r reply) { mu.Lock(); defer mu.Unlock(); enc.Encode(r) }
	c.emit = func(event string, data any) { write(reply{Event: event, Data: data}) }
	c.start()
	lines := bufio.NewScanner(in)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var q request
		if json.Unmarshal(lines.Bytes(), &q) != nil {
			continue
		}
		if q.Method == "leave" {
			break
		}
		go func() { write(c.answer(q)) }()
	}
	c.leave()
}

// onWake calls back each time the computer resumes from sleep.
func onWake(f func()) {
	const callback, resumeAutomatic = 2, 0x12
	p := &struct{ call, context uintptr }{call: syscall.NewCallback(func(_, kind, _ uintptr) uintptr {
		if kind == resumeAutomatic {
			go f()
		}
		return 0
	})}
	var h uintptr
	windows.NewLazySystemDLL("powrprof.dll").NewProc("PowerRegisterSuspendResumeNotification").
		Call(callback, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&h)))
	keep = p
}

var keep any // what Windows holds a pointer to

func main() {
	letGo()
	if len(os.Args) > 2 && os.Args[1] == workerFlag {
		worker(os.Args[2:], os.Stdout)
		return
	}
	demoMode := flag.Bool("demo", false, "用模拟数据运行，不接触硬件")
	host := flag.String("host", "", "带窗口的程序")
	pid := flag.Int("pid", 0, "带窗口的程序的进程")
	flag.Parse()
	c := makeCore(*demoMode, *host, *pid)
	if !*demoMode {
		onWake(c.wake)
		c.limit.plan.Cap(0) // in case the last run was cut off
		if w := loadConfig().Limit; w != 0 {
			go c.limit.Set(w)
		}
		c.watchKeys()
	}
	c.network = newMonitor(c.demo, c.admin)
	c.network.start()
	run(c)
}

func makeCore(demo bool, host string, pid int) *core {
	if demo {
		c := newCore(newDemo(), newDemoDrives(), &demoStarter{})
		c.demo, c.sounds = true, newDemoSounds()
		c.boost = newBooster(c.sounds, boost{}, func(boost) error { return nil })
		c.limit.plan, c.limit.watts = demoPlan{}, func() (float64, error) { return *c.tools.Power().CPU, nil }
		return c
	}
	t := &cli{dir: ownTools()}
	c := newCore(t, &usbDrives{}, windowsStarter{host})
	c.admin, c.host, c.hostPID, c.toolDir = isAdmin(), host, pid, t.dir
	c.limit.plan, c.limit.watts = newWindowsPlan(), new(powerMeter).cpuWatts
	c.saveLimit = func(w int) error { return changeConfig(func(c *config) { c.Limit = w }) }
	cfg := loadConfig()
	c.sounds, c.tabs, c.night = &windowsSounds{}, cfg.Tabs, cfg.Night
	c.boost = newBooster(c.sounds, cfg.Boost, func(b boost) error { return changeConfig(func(c *config) { c.Boost = b }) })
	c.saveTabs = func(tabs []string) error { return changeConfig(func(c *config) { c.Tabs = tabs }) }
	c.last = firstLook()
	c.chosen = c.last
	c.save = func(l savedLook) error { return changeConfig(func(c *config) { c.Look = &l }) }
	return c
}
