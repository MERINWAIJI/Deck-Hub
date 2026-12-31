package main

import "unsafe"

var (
	memoryStatus = kernel32.NewProc("GlobalMemoryStatusEx")
	nvmlMemory   = nvml.NewProc("nvmlDeviceGetMemoryInfo_v2")
)

// memory is how much of the computer's memory is in use and how much there
// is, in MB. 0, 0 when unknown.
func memory() (used, total int) {
	var m struct { // MEMORYSTATUSEX
		size, load  uint32
		total, free uint64
		_           [5]uint64
	}
	m.size = uint32(unsafe.Sizeof(m))
	if r, _, _ := memoryStatus.Call(uintptr(unsafe.Pointer(&m))); r == 0 {
		return 0, 0
	}
	return int((m.total - m.free) >> 20), int(m.total >> 20)
}

// gpuMemory is the same for the open graphics card. What the driver keeps
// for itself does not count as used, as in nvidia-smi.
func (p *powerMeter) gpuMemory() (used, total int) {
	var m struct { // nvmlMemory_v2_t
		version                     uint32
		total, reserved, free, used uint64
	}
	m.version = uint32(unsafe.Sizeof(m)) | 2<<24
	if r, _, _ := nvmlMemory.Call(p.card, uintptr(unsafe.Pointer(&m))); r != 0 {
		return 0, 0
	}
	return int(m.used >> 20), int(m.total >> 20)
}
