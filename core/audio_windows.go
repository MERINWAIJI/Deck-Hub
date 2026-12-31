package main

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Whether the speakers and the microphone are muted, as Windows has it for
// the devices in use. The calls need COM on the thread they come from.

var (
	clsidDeviceEnumerator = windows.GUID{Data1: 0xbcde0395, Data2: 0xe52f, Data3: 0x467c,
		Data4: [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e}}
	iidDeviceEnumerator = windows.GUID{Data1: 0xa95664d2, Data2: 0x9614, Data3: 0x4f35,
		Data4: [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6}}
	iidEndpointVolume = windows.GUID{Data1: 0x5cdf2c82, Data2: 0x841e, Data3: 0x4546,
		Data4: [8]byte{0x97, 0x22, 0x0c, 0xf7, 0x40, 0x78, 0x22, 0x9a}}
)

const (
	enumeratorDefault = 4  // IMMDeviceEnumerator
	deviceActivate    = 3  // IMMDevice
	volumeSetMute     = 14 // IAudioEndpointVolume
	volumeGetMute     = 15

	speakers   = 0 // eRender
	microphone = 1 // eCapture

	forSound = 0 // eConsole
	forCalls = 2 // eCommunications
)

// volumeOf opens the volume of the speakers or microphone in use.
func volumeOf(flow, role uintptr) (*comObject, error) {
	var list, dev, vol *comObject
	const inprocServer = 1
	r, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&clsidDeviceEnumerator)), 0, inprocServer,
		uintptr(unsafe.Pointer(&iidDeviceEnumerator)), uintptr(unsafe.Pointer(&list)))
	if err := hresult(r); err != nil {
		return nil, err
	}
	defer list.release()
	if err := list.call(enumeratorDefault, flow, role, uintptr(unsafe.Pointer(&dev))); err != nil {
		return nil, err // there may be none
	}
	defer dev.release()
	err := dev.call(deviceActivate, uintptr(unsafe.Pointer(&iidEndpointVolume)), inprocServer, 0, uintptr(unsafe.Pointer(&vol)))
	return vol, err
}

func muted(flow uintptr) (bool, error) {
	vol, err := volumeOf(flow, forSound)
	if err != nil {
		return false, err
	}
	defer vol.release()
	var on int32
	err = vol.call(volumeGetMute, uintptr(unsafe.Pointer(&on)))
	return on != 0, err
}

// setMuted mutes, or unmutes, the device for sound and the one for calls,
// which are often the same.
func setMuted(flow uintptr, on bool) error {
	var v uintptr
	if on {
		v = 1
	}
	set := func(role uintptr) error {
		vol, err := volumeOf(flow, role)
		if err != nil {
			return err
		}
		defer vol.release()
		return vol.call(volumeSetMute, v, 0)
	}
	return errors.Join(set(forSound), set(forCalls))
}
