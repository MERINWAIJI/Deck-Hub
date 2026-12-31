package main

import (
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// watchKeys answers the function keys and keeps their lights right. The
// BIOS talks to administrators alone; without those rights only the
// lights of mute and the microphone follow what Windows has.
func (c *core) watchKeys() {
	look := make(chan struct{}, 1) // look at the states now
	check := func() {
		select {
		case look <- struct{}{}:
		default:
		}
	}
	var gmode atomic.Bool
	go func() {
		inCOM(func() {
			for {
				var on []funcKey
				if gmode.Load() {
					on = append(on, keyG)
				}
				if m, err := muted(speakers); err == nil && m {
					on = append(on, keyMute)
				}
				if m, err := muted(microphone); err == nil && m {
					on = append(on, keyMic)
				}
				c.mark(on)
				select {
				case <-look:
				case <-time.After(300 * time.Millisecond):
				}
			}
		})
	}()
	if !c.admin {
		return
	}

	readG := func() {
		if on, err := gameShift(); err == nil {
			gmode.Store(on)
			check()
		}
	}
	go func() {
		for {
			readG()
			time.Sleep(3 * time.Second)
		}
	}()
	go hotKey(vkF17, func() {
		c.toggleGMode()
		readG()
	})

	pressed := make(chan funcKey, 8)
	go inCOM(func() {
		taps := doubles{}
		for k := range pressed {
			if !taps.press(k, time.Now()) {
				continue
			}
			flow := map[funcKey]uintptr{keyMute: speakers, keyMic: microphone}[k]
			if m, err := muted(flow); err == nil {
				setMuted(flow, !m)
				check()
			}
		}
	})
	go func() {
		for {
			biosEvents(func(words []uint16) {
				for _, k := range pressedIn(words) {
					select {
					case pressed <- k:
					default:
					}
				}
			})
			time.Sleep(10 * time.Second)
		}
	}()
}

// inCOM runs work on a thread that may call COM.
func inCOM(work func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED)
	defer windows.CoUninitialize()
	work()
}

const vkF17 = 0x80 // what the G key sends

// hotKey calls press, one at a time, whenever the key vk is pressed in any
// program. Presses during a call are dropped.
func hotKey(vk uintptr, press func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const noRepeat, wmHotKey = 0x4000, 0x312
	if ok, _, _ := user32.NewProc("RegisterHotKey").Call(0, 1, noRepeat, vk); ok == 0 {
		return // another program has it
	}
	var busy atomic.Bool
	next := user32.NewProc("GetMessageW")
	var m struct {
		hwnd    uintptr
		msg     uint32
		w, l    uintptr
		time    uint32
		x, y, _ int32
	}
	for {
		if r, _, _ := next.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			return
		}
		if m.msg == wmHotKey && busy.CompareAndSwap(false, true) {
			go func() { defer busy.Store(false); press() }()
		}
	}
}
