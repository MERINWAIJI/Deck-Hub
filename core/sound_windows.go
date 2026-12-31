package main

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The sound devices and the volume of each program, by Windows' Core
// Audio. Which device is in use can only be set by IPolicyConfig, which
// Microsoft does not document but its own settings use.

var (
	iidSessionManager = windows.GUID{Data1: 0x77aa99a0, Data2: 0x1bd6, Data3: 0x484f,
		Data4: [8]byte{0x8b, 0xc7, 0x2c, 0x65, 0x4c, 0x9a, 0x9b, 0x6f}}
	iidSessionControl2 = windows.GUID{Data1: 0xbfb7ff88, Data2: 0x7239, Data3: 0x4fc9,
		Data4: [8]byte{0x8f, 0xa2, 0x07, 0xc9, 0x50, 0xbe, 0x9c, 0x6d}}
	iidSimpleVolume = windows.GUID{Data1: 0x87ce5498, Data2: 0x68d6, Data3: 0x44e5,
		Data4: [8]byte{0x92, 0x15, 0x6d, 0xa4, 0x7e, 0xf8, 0x83, 0xd8}}
	clsidPolicyConfig = windows.GUID{Data1: 0x870af99c, Data2: 0x171d, Data3: 0x4f9e,
		Data4: [8]byte{0xaf, 0x0d, 0xe6, 0x3d, 0xf4, 0x0c, 0x2b, 0xc9}}
	iidPolicyConfig = windows.GUID{Data1: 0xf8679f50, Data2: 0x850a, Data3: 0x41cf,
		Data4: [8]byte{0x9c, 0x72, 0x43, 0x0f, 0x29, 0x02, 0x90, 0xc8}}
	keyFriendlyName = struct {
		set windows.GUID
		id  uint32
	}{windows.GUID{Data1: 0xa45c254e, Data2: 0xdf1c, Data3: 0x4efd,
		Data4: [8]byte{0x80, 0x20, 0x67, 0xd1, 0x46, 0xa8, 0x50, 0xe0}}, 14}

	propVariantClear = ole32.NewProc("PropVariantClear")
)

const (
	enumeratorList   = 3 // IMMDeviceEnumerator
	enumeratorDevice = 5
	listCount        = 3 // IMMDeviceCollection and IAudioSessionEnumerator
	listItem         = 4
	deviceStore      = 4 // IMMDevice
	deviceID         = 5
	storeGet         = 5 // IPropertyStore
	volumeSet        = 7 // IAudioEndpointVolume
	volumeGet        = 9
	managerSessions  = 5 // IAudioSessionManager2
	sessionState     = 3 // IAudioSessionControl2
	sessionProcess   = 14
	simpleSet        = 3 // ISimpleAudioVolume
	simpleGet        = 4
	simpleSetMute    = 5
	simpleGetMute    = 6
	policySetDefault = 13 // IPolicyConfig

	sessionActive  = 1
	sessionExpired = 2
	deviceActive   = 1
)

type windowsSounds struct{ names programNames }

// create makes a COM object of class.
func create(class, iid *windows.GUID) (o *comObject, err error) {
	const inprocServer = 1
	r, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(class)), 0, inprocServer,
		uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&o)))
	return o, hresult(r)
}

// open hands Windows' list of sound devices to work.
func (*windowsSounds) open(work func(list *comObject) error) (err error) {
	inCOM(func() {
		var list *comObject
		if list, err = create(&clsidDeviceEnumerator, &iidDeviceEnumerator); err == nil {
			defer list.release()
			err = work(list)
		}
	})
	if err != nil {
		err = fmt.Errorf("Windows 的声音服务没有照做（%w）", err)
	}
	return err
}

// each hands the items of a collection to use, which must not keep them.
func (o *comObject) each(use func(item *comObject) error) error {
	var n uint32
	if err := o.call(listCount, uintptr(unsafe.Pointer(&n))); err != nil {
		return err
	}
	for i := range n {
		var item *comObject
		if o.call(listItem, uintptr(i), uintptr(unsafe.Pointer(&item))) != nil {
			continue // it left meanwhile
		}
		err := use(item)
		item.release()
		if err != nil {
			return err
		}
	}
	return nil
}

func eachDevice(list *comObject, flow uintptr, use func(dev *comObject) error) error {
	var all *comObject
	if err := list.call(enumeratorList, flow, deviceActive, uintptr(unsafe.Pointer(&all))); err != nil {
		return err
	}
	defer all.release()
	return all.each(use)
}

func (o *comObject) activate(iid *windows.GUID) (got *comObject, err error) {
	const inprocServer = 1
	err = o.call(deviceActivate, uintptr(unsafe.Pointer(iid)), inprocServer, 0, uintptr(unsafe.Pointer(&got)))
	return got, err
}

func idOf(dev *comObject) string {
	var p *uint16
	if dev.call(deviceID, uintptr(unsafe.Pointer(&p))) != nil || p == nil {
		return ""
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(p))
	return windows.UTF16PtrToString(p)
}

func nameOf(dev *comObject) string {
	var store *comObject
	if dev.call(deviceStore, 0, uintptr(unsafe.Pointer(&store))) != nil {
		return "未知设备"
	}
	defer store.release()
	const wideText = 31
	v := new(variant)
	if store.call(storeGet, uintptr(unsafe.Pointer(&keyFriendlyName)), uintptr(unsafe.Pointer(v))) != nil || v.kind != wideText {
		return "未知设备"
	}
	defer propVariantClear.Call(uintptr(unsafe.Pointer(v)))
	return windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&v.data)))
}

// level reads a volume and whether it is muted, by the methods of o that
// tell them.
func (o *comObject) level(get, getMute int) (percent int, muted bool, err error) {
	var v float32
	var m int32
	err = errors.Join(o.call(get, uintptr(unsafe.Pointer(&v))), o.call(getMute, uintptr(unsafe.Pointer(&m))))
	return int(math.Round(float64(v) * 100)), m != 0, err
}

// setLevel sets a volume by the method set of o. Go hands the bits of the
// number over where Windows looks for it.
func (o *comObject) setLevel(set int, percent int) error {
	v := float32(min(100, max(0, percent))) / 100
	return o.call(set, uintptr(math.Float32bits(v)), 0)
}

func (o *comObject) setMute(set int, on bool) error {
	var v uintptr
	if on {
		v = 1
	}
	return o.call(set, v, 0)
}

func (w *windowsSounds) View() (v soundView, err error) {
	v = soundView{Out: []soundDevice{}, In: []soundDevice{}, Apps: []soundApp{}}
	err = w.open(func(list *comObject) error {
		for flow, to := range map[uintptr]*[]soundDevice{speakers: &v.Out, microphone: &v.In} {
			used := ""
			var dev *comObject
			if list.call(enumeratorDefault, flow, forSound, uintptr(unsafe.Pointer(&dev))) == nil { // there may be none
				used = idOf(dev)
				dev.release()
			}
			err := eachDevice(list, flow, func(dev *comObject) error {
				d := soundDevice{ID: idOf(dev), Name: nameOf(dev)}
				d.Used = d.ID == used
				if vol, err := dev.activate(&iidEndpointVolume); err == nil {
					d.Volume, d.Muted, _ = vol.level(volumeGet, volumeGetMute)
					vol.release()
				}
				*to = append(*to, d)
				return nil
			})
			if err != nil {
				return err
			}
		}
		return w.eachApp(list, func(a soundApp, _ *comObject) error { v.Apps = addApp(v.Apps, a); return nil })
	})
	return v, err
}

// eachApp goes through what programs play, on all the devices.
func (w *windowsSounds) eachApp(list *comObject, use func(a soundApp, vol *comObject) error) error {
	return eachDevice(list, speakers, func(dev *comObject) error {
		manager, err := dev.activate(&iidSessionManager)
		if err != nil {
			return nil // a device may do without
		}
		defer manager.release()
		var all *comObject
		if err := manager.call(managerSessions, uintptr(unsafe.Pointer(&all))); err != nil {
			return nil
		}
		defer all.release()
		return all.each(func(s *comObject) error {
			var control, vol *comObject
			if s.call(comQuery, uintptr(unsafe.Pointer(&iidSessionControl2)), uintptr(unsafe.Pointer(&control))) != nil {
				return nil
			}
			defer control.release()
			if s.call(comQuery, uintptr(unsafe.Pointer(&iidSimpleVolume)), uintptr(unsafe.Pointer(&vol))) != nil {
				return nil
			}
			defer vol.release()
			var state, pid uint32
			if control.call(sessionState, uintptr(unsafe.Pointer(&state))) != nil || state == sessionExpired {
				return nil
			}
			control.call(sessionProcess, uintptr(unsafe.Pointer(&pid)))
			a := soundApp{Playing: state == sessionActive}
			if a.ID, a.Name = w.names.of(pid); a.ID == "" {
				return nil
			}
			if a.Volume, a.Muted, err = vol.level(simpleGet, simpleGetMute); err != nil {
				return nil
			}
			return use(a, vol)
		})
	})
}

func (w *windowsSounds) Use(id string) error {
	return w.open(func(*comObject) error {
		policy, err := create(&clsidPolicyConfig, &iidPolicyConfig)
		if err != nil {
			return err
		}
		defer policy.release()
		p, err := windows.UTF16PtrFromString(id)
		if err != nil {
			return err
		}
		for role := range uintptr(3) { // for sound, for media and for calls
			err = errors.Join(err, policy.call(policySetDefault, uintptr(unsafe.Pointer(p)), role))
		}
		return err
	})
}

func (w *windowsSounds) device(id string, work func(vol *comObject) error) error {
	return w.open(func(list *comObject) error {
		p, err := windows.UTF16PtrFromString(id)
		if err != nil {
			return err
		}
		var dev *comObject
		if err := list.call(enumeratorDevice, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&dev))); err != nil {
			return err
		}
		defer dev.release()
		vol, err := dev.activate(&iidEndpointVolume)
		if err != nil {
			return err
		}
		defer vol.release()
		return work(vol)
	})
}

func (w *windowsSounds) app(id string, work func(vol *comObject) error) error {
	found := false
	err := w.open(func(list *comObject) error {
		return w.eachApp(list, func(a soundApp, vol *comObject) error {
			if a.ID != id {
				return nil
			}
			found = true
			return work(vol)
		})
	})
	if err == nil && !found {
		err = errors.New("这个程序已经不再播放声音")
	}
	return err
}

func (w *windowsSounds) SetVolume(id string, v int) error {
	return w.device(id, func(vol *comObject) error { return vol.setLevel(volumeSet, v) })
}

func (w *windowsSounds) Mute(id string, on bool) error {
	return w.device(id, func(vol *comObject) error { return vol.setMute(volumeSetMute, on) })
}

func (w *windowsSounds) SetAppVolume(id string, v int) error {
	return w.app(id, func(vol *comObject) error { return vol.setLevel(simpleSet, v) })
}

func (w *windowsSounds) MuteApp(id string, on bool) error {
	return w.app(id, func(vol *comObject) error { return vol.setMute(simpleSetMute, on) })
}

func (w *windowsSounds) Adjust(to func(string, int) int) error {
	return w.open(func(list *comObject) error {
		return w.eachApp(list, func(a soundApp, vol *comObject) error {
			if v := to(a.ID, a.Volume); v != a.Volume {
				vol.setLevel(simpleSet, v) // one that just ended is no failure
			}
			return nil
		})
	})
}

// programNames knows what programs call themselves, by their file.
type programNames struct {
	mu    sync.Mutex
	names map[string]string
}

// of tells the file and the name of a running program; nothing if it has
// ended. Windows' own sounds have no process.
func (n *programNames) of(pid uint32) (id, name string) {
	if pid == 0 {
		return "system", "系统声音"
	}
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", ""
	}
	defer windows.CloseHandle(proc)
	var buf [windows.MAX_LONG_PATH]uint16
	size := uint32(len(buf))
	if windows.QueryFullProcessImageName(proc, 0, &buf[0], &size) != nil {
		return "", ""
	}
	path := windows.UTF16ToString(buf[:size])
	id = strings.ToLower(path)
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.names == nil {
		n.names = map[string]string{}
	}
	if n.names[id] == "" {
		n.names[id] = description(path)
	}
	return id, n.names[id]
}

// description is what the file of a program says it is, or its file name.
func description(path string) string {
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil || size == 0 {
		return name
	}
	b := make([]byte, size)
	block := unsafe.Pointer(&b[0])
	if windows.GetFileVersionInfo(path, 0, size, block) != nil {
		return name
	}
	var lang *[2]uint16
	var n uint32
	if windows.VerQueryValue(block, `\VarFileInfo\Translation`, unsafe.Pointer(&lang), &n) != nil || n < 4 {
		return name
	}
	var text *uint16
	if windows.VerQueryValue(block, fmt.Sprintf(`\StringFileInfo\%04x%04x\FileDescription`, lang[0], lang[1]), unsafe.Pointer(&text), &n) != nil || n < 2 {
		return name
	}
	if s := strings.TrimSpace(windows.UTF16PtrToString(text)); s != "" {
		return s
	}
	return name
}
