package main

import (
	"errors"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The CPU's power comes from the energy counters of the processor itself,
// which Windows offers as a performance counter; the graphics card's from
// Nvidia's driver. Neither needs a driver of ours.

var (
	pdh             = windows.NewLazySystemDLL("pdh.dll")
	pdhOpenQuery    = pdh.NewProc("PdhOpenQueryW")
	pdhAddCounter   = pdh.NewProc("PdhAddEnglishCounterW")
	pdhCollect      = pdh.NewProc("PdhCollectQueryData")
	pdhValue        = pdh.NewProc("PdhGetFormattedCounterValue")
	nvml            = windows.NewLazySystemDLL("nvml.dll") // with the driver
	nvmlInit        = nvml.NewProc("nvmlInit_v2")
	nvmlShutdown    = nvml.NewProc("nvmlShutdown")
	nvmlDevice      = nvml.NewProc("nvmlDeviceGetHandleByIndex_v2")
	nvmlPower       = nvml.NewProc("nvmlDeviceGetPowerUsage")
	nvmlLimit       = nvml.NewProc("nvmlDeviceGetEnforcedPowerLimit")
	cfgmgr          = windows.NewLazySystemDLL("cfgmgr32.dll")
	cmIDListSize    = cfgmgr.NewProc("CM_Get_Device_ID_List_SizeW")
	cmIDList        = cfgmgr.NewProc("CM_Get_Device_ID_ListW")
	cmLocate        = cfgmgr.NewProc("CM_Locate_DevNodeW")
	cmProperty      = cfgmgr.NewProc("CM_Get_DevNode_PropertyW")
	displayClass, _ = windows.UTF16PtrFromString("{4d36e968-e325-11ce-bfc1-08002be10318}")
)

// powerMeter reads the power, one reading at a time.
type powerMeter struct {
	mu      sync.Mutex
	query   uintptr
	counter uintptr
	noCPU   bool
	cores   []coreClock // the counters of the frequency
	small   float64     // corrects that of efficiency cores
	speed   bool        // whether the frequency is wanted
	last    time.Time   // of the CPU's counter
	card    uintptr     // open in Nvidia's library while not 0
}

// stale is how old the last count may be: the counter tells the average
// since then.
const (
	stale    = 8 * time.Second
	shortest = 500 * time.Millisecond
)

func (p *powerMeter) read() (w Power) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.speed = true
	w.RAM, w.RAMTotal = memory()
	if v, err := p.cpu(); err == nil {
		w.CPU = &v
		p.clocks(&w)
	}
	// Asking a sleeping graphics card would wake it.
	if p.card == 0 && nvidiaAsleep() {
		w.GPUAsleep = true
		return w
	}
	if v, limit, err := p.gpu(); err == nil {
		w.GPU, w.GPULimit = &v, limit
		w.GPUMHz, w.GPUTop = p.gpuClocks()
		w.VRAM, w.VRAMTotal = p.gpuMemory()
	}
	return w
}

func (p *powerMeter) cpu() (watts float64, err error) {
	if p.noCPU {
		return 0, errors.ErrUnsupported
	}
	if p.query == 0 {
		path, _ := windows.UTF16PtrFromString(`\Energy Meter(RAPL_Package0_PKG)\Power`)
		var q uintptr
		if r, _, _ := pdhOpenQuery.Call(0, 0, uintptr(unsafe.Pointer(&q))); r != 0 {
			return 0, windows.Errno(r)
		}
		if r, _, _ := pdhAddCounter.Call(q, uintptr(unsafe.Pointer(path)), 0, uintptr(unsafe.Pointer(&p.counter))); r != 0 {
			p.noCPU = true // this processor or Windows has none
			return 0, windows.Errno(r)
		}
		if p.speed {
			p.addClocks(q)
		}
		p.query = q
	}
	collect := func() error {
		p.last = time.Now()
		if r, _, _ := pdhCollect.Call(p.query); r != 0 {
			return windows.Errno(r)
		}
		return nil
	}
	if time.Since(p.last) > stale {
		if err := collect(); err != nil {
			return 0, err
		}
	}
	// Over a shorter time the counters make no sense.
	time.Sleep(shortest - time.Since(p.last))
	if err := collect(); err != nil {
		return 0, err
	}
	milli, err := counterValue(p.counter)
	return milli / 1000, err
}

func counterValue(counter uintptr) (float64, error) {
	const asDouble = 0x200
	var v struct {
		status uint32
		_      uint32
		value  float64
	}
	if counter == 0 {
		return 0, errors.ErrUnsupported
	}
	if r, _, _ := pdhValue.Call(counter, asDouble, 0, uintptr(unsafe.Pointer(&v))); r != 0 {
		return 0, windows.Errno(r)
	}
	return v.value, nil
}

func (p *powerMeter) gpu() (watts, limit float64, err error) {
	if err := nvml.Load(); err != nil {
		return 0, 0, err
	}
	if p.card == 0 {
		if r, _, _ := nvmlInit.Call(); r != 0 {
			return 0, 0, errors.New("nvml")
		}
		if r, _, _ := nvmlDevice.Call(0, uintptr(unsafe.Pointer(&p.card))); r != 0 {
			p.card = 0
			nvmlShutdown.Call()
			return 0, 0, errors.New("nvml")
		}
	}
	var now, top uint32
	if r, _, _ := nvmlPower.Call(p.card, uintptr(unsafe.Pointer(&now))); r != 0 {
		p.close() // the driver may have been updated or the card gone
		return 0, 0, errors.New("nvml")
	}
	if r, _, _ := nvmlLimit.Call(p.card, uintptr(unsafe.Pointer(&top))); r != 0 {
		top = 0
	}
	return float64(now) / 1000, float64(top) / 1000, nil
}

func (p *powerMeter) close() {
	if p.card != 0 {
		p.card = 0
		nvmlShutdown.Call()
	}
}

// rest lets go of the graphics card, so that it can sleep.
func (p *powerMeter) rest() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.close()
}

// nvidiaAsleep reports whether the computer has a graphics card of Nvidia's
// and it is turned off to save power. Asking Windows does not wake it.
func nvidiaAsleep() bool {
	const stateD3 = 4
	return cardState() == stateD3
}

// cardState is the power state of the first card of Nvidia's, or 0.
func cardState() uint32 {
	const byClass, present = 0x200, 0x100
	var n uint32
	if r, _, _ := cmIDListSize.Call(uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(displayClass)), byClass|present); r != 0 || n == 0 {
		return 0
	}
	buf := make([]uint16, n)
	if r, _, _ := cmIDList.Call(uintptr(unsafe.Pointer(displayClass)), uintptr(unsafe.Pointer(&buf[0])), uintptr(n), byClass|present); r != 0 {
		return 0
	}
	for i := 0; i < len(buf) && buf[i] != 0; {
		id := windows.UTF16ToString(buf[i:])
		if strings.Contains(strings.ToUpper(id), "VEN_10DE") {
			var node uint32
			if r, _, _ := cmLocate.Call(uintptr(unsafe.Pointer(&node)), uintptr(unsafe.Pointer(&buf[i])), 0); r != 0 {
				return 0
			}
			return powerState(node)
		}
		for buf[i] != 0 {
			i++
		}
		i++
	}
	return 0
}

// powerState is the last power state of a device: 1 for on, 4 for D3.
func powerState(node uint32) uint32 {
	key := struct { // DEVPKEY_Device_PowerData
		windows.GUID
		id uint32
	}{windows.GUID{Data1: 0xa45c254e, Data2: 0xdf1c, Data3: 0x4efd, Data4: [8]byte{0x80, 0x20, 0x67, 0xd1, 0x46, 0xa8, 0x50, 0xe0}}, 32}
	var data [16]uint32 // CM_POWER_DATA: its size, the state, more
	size, kind := uint32(unsafe.Sizeof(data)), uint32(0)
	if r, _, _ := cmProperty.Call(uintptr(node), uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&kind)),
		uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&size)), 0); r != 0 {
		return 0
	}
	return data[1]
}

func (c *cli) Power() Power { return c.meter.read() }

func (c *cli) Rest() { c.meter.rest() }

// cpuWatts reads the CPU alone.
func (p *powerMeter) cpuWatts() (float64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cpu()
}
