package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	powrprof       = windows.NewLazySystemDLL("powrprof.dll")
	getScheme      = powrprof.NewProc("PowerGetActiveScheme")
	setScheme      = powrprof.NewProc("PowerSetActiveScheme")
	readOnMains    = powrprof.NewProc("PowerReadACValueIndex")
	readOnBattery  = powrprof.NewProc("PowerReadDCValueIndex")
	writeOnMains   = powrprof.NewProc("PowerWriteACValueIndex")
	writeOnBattery = powrprof.NewProc("PowerWriteDCValueIndex")

	processorSettings = windows.GUID{Data1: 0x54533251, Data2: 0x82be, Data3: 0x4824, Data4: [8]byte{0x96, 0xc1, 0x47, 0xb6, 0x0b, 0x74, 0x0d, 0x00}}
	// The highest frequency of the small cores and of the big ones.
	maxFrequency = [2]windows.GUID{
		{Data1: 0x75b0ae3f, Data2: 0xbce0, Data3: 0x45a7, Data4: [8]byte{0x8c, 0x89, 0xc9, 0x61, 0x1c, 0x25, 0xe1, 0x00}},
		{Data1: 0x75b0ae3f, Data2: 0xbce0, Data3: 0x45a7, Data4: [8]byte{0x8c, 0x89, 0xc9, 0x61, 0x1c, 0x25, 0xe1, 0x01}},
	}
)

// planBefore is what a power plan of Windows had before it was changed.
type planBefore struct {
	Scheme windows.GUID `json:"scheme"`
	MHz    [4]uint32    `json:"mhz"` // small and big cores on mains, then on battery
}

// windowsPlan caps the frequency in the active power plan. What was there
// before is in a file while it is changed, so that it can be put back even
// after the app or the computer was cut off.
type windowsPlan struct{ file string }

func newWindowsPlan() *windowsPlan {
	return &windowsPlan{filepath.Join(filepath.Dir(configPath()), "power-before.json")}
}

func activeScheme() (g windows.GUID, err error) {
	var p *windows.GUID
	if r, _, _ := getScheme.Call(0, uintptr(unsafe.Pointer(&p))); r != 0 {
		return g, windows.Errno(r)
	}
	g = *p
	windows.LocalFree(windows.Handle(unsafe.Pointer(p)))
	return g, nil
}

func eachFrequency(scheme windows.GUID, mhz *[4]uint32, mains, battery *windows.LazyProc, write bool) error {
	for i := range mhz {
		proc := mains
		if i >= 2 {
			proc = battery
		}
		arg := uintptr(unsafe.Pointer(&mhz[i]))
		if write {
			arg = uintptr(mhz[i])
		}
		if r, _, _ := proc.Call(0, uintptr(unsafe.Pointer(&scheme)), uintptr(unsafe.Pointer(&processorSettings)),
			uintptr(unsafe.Pointer(&maxFrequency[i%2])), arg); r != 0 {
			return windows.Errno(r)
		}
	}
	return nil
}

func (b *planBefore) read() error {
	return eachFrequency(b.Scheme, &b.MHz, readOnMains, readOnBattery, false)
}
func (b *planBefore) write() error {
	return eachFrequency(b.Scheme, &b.MHz, writeOnMains, writeOnBattery, true)
}

func (p *windowsPlan) saved() *planBefore {
	b, err := os.ReadFile(p.file)
	if err != nil {
		return nil
	}
	var s planBefore
	if json.Unmarshal(b, &s) != nil {
		return nil
	}
	return &s
}

func (p *windowsPlan) Cap(mhz int) error {
	now, err := activeScheme()
	if err != nil {
		return err
	}
	before := p.saved()
	if before != nil && (mhz == 0 || before.Scheme != now) {
		if err := before.write(); err != nil {
			return err
		}
		if before.Scheme == now {
			setScheme.Call(0, uintptr(unsafe.Pointer(&now))) // has it take effect
		}
		if err := os.Remove(p.file); err != nil {
			return err
		}
		before = nil
	}
	if mhz == 0 {
		return nil
	}
	if before == nil {
		before = &planBefore{Scheme: now}
		if err := before.read(); err != nil {
			return err
		}
		b, _ := json.Marshal(before)
		if err := os.MkdirAll(filepath.Dir(p.file), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p.file, b, 0o644); err != nil {
			return err
		}
	}
	capped := planBefore{Scheme: now}
	for i, was := range before.MHz { // a lower cap of the user's stays
		capped.MHz[i] = uint32(mhz)
		if was != 0 {
			capped.MHz[i] = min(was, uint32(mhz))
		}
	}
	if err := capped.write(); err != nil {
		return err
	}
	if r, _, _ := setScheme.Call(0, uintptr(unsafe.Pointer(&now))); r != 0 {
		return windows.Errno(r)
	}
	return nil
}
