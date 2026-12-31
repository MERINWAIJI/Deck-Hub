package main

import (
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	getCPUSets = kernel32.NewProc("GetSystemCpuSetInformation")
	nvmlClock  = nvml.NewProc("nvmlDeviceGetClockInfo")
	nvmlTop    = nvml.NewProc("nvmlDeviceGetMaxClockInfo")
)

// coreClock is the counter of one logical processor's frequency.
type coreClock struct {
	counter uintptr
	big     bool // a performance core, where there are two kinds
}

// addClocks adds the counters of the frequency to the query. The ones that
// Windows does not have stay out.
func (p *powerMeter) addClocks(query uintptr) {
	add := func(instance string) (counter uintptr) {
		path, _ := windows.UTF16PtrFromString(`\Processor Information(` + instance + `)\Actual Frequency`)
		if r, _, _ := pdhAddCounter.Call(query, uintptr(unsafe.Pointer(path)), 0, uintptr(unsafe.Pointer(&counter))); r != 0 {
			return 0
		}
		return counter
	}
	p.small = smallScale()
	for _, c := range logicalCPUs() {
		if n := add(fmt.Sprintf("%d,%d", c.group, c.index)); n != 0 {
			p.cores = append(p.cores, coreClock{n, c.big})
		}
	}
}

// clocks fills in the frequency at the last collection.
func (p *powerMeter) clocks(w *Power) {
	for _, c := range p.cores {
		if v, err := counterValue(c.counter); err == nil && c.big {
			w.CPUMHz = max(w.CPUMHz, int(v))
		} else if err == nil {
			w.SmallMHz = max(w.SmallMHz, int(v*p.small))
		}
	}
}

// smallScale corrects the frequency of the efficiency cores. Windows works
// it out from the base frequency of the performance cores, which is higher,
// so it tells too much; the total has the same fault. Counting the cycles of
// an i9-13900HX showed 0.71 to 0.73, which is 1.6 GHz over 2.2 GHz, the two
// base frequencies. 0 for other processors: better no number than a wrong one.
func smallScale() float64 {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err != nil {
		return 0
	}
	defer k.Close()
	if name, _, _ := k.GetStringValue("ProcessorNameString"); strings.Contains(name, "i9-13900HX") {
		return 1.6 / 2.2
	}
	return 0
}

// gpuClocks is the frequency of the graphics card and its highest, 0 for
// what the driver does not tell.
func (p *powerMeter) gpuClocks() (now, top int) {
	const graphics = 0
	var a, b uint32
	if r, _, _ := nvmlClock.Call(p.card, graphics, uintptr(unsafe.Pointer(&a))); r != 0 {
		a = 0
	}
	if r, _, _ := nvmlTop.Call(p.card, graphics, uintptr(unsafe.Pointer(&b))); r != 0 {
		b = 0
	}
	return int(a), int(b)
}

type logicalCPU struct {
	group uint16
	index uint8
	big   bool // of the most powerful kind
}

func logicalCPUs() (list []logicalCPU) {
	type cpuSet struct { // SYSTEM_CPU_SET_INFORMATION
		size, kind, id           uint32
		group                    uint16
		index, core, cache, numa uint8
		efficiency, flags        uint8
		_                        uint32
		_                        uint64
	}
	var need uint32
	getCPUSets.Call(0, 0, uintptr(unsafe.Pointer(&need)), 0, 0)
	n := int(need) / int(unsafe.Sizeof(cpuSet{}))
	if n == 0 {
		return nil
	}
	sets := make([]cpuSet, n)
	if r, _, _ := getCPUSets.Call(uintptr(unsafe.Pointer(&sets[0])), uintptr(need), uintptr(unsafe.Pointer(&need)), 0, 0); r == 0 ||
		sets[0].size != uint32(unsafe.Sizeof(sets[0])) {
		return nil
	}
	var top uint8
	for _, s := range sets {
		top = max(top, s.efficiency)
	}
	for _, s := range sets {
		list = append(list, logicalCPU{s.group, s.index, s.efficiency == top})
	}
	return list
}
