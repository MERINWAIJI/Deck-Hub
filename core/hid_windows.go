package main

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Writing the keys one by one through alienrgb-cli resets and refreshes an
// APIv5 keyboard once per key. This sends all of them and refreshes once,
// with the packets of alien-tools' own SDK (Functions::SetMultiAction).

var (
	hidDLL           = windows.NewLazySystemDLL("hid.dll")
	hidSetFeature    = hidDLL.NewProc("HidD_SetFeature")
	hidGetFeature    = hidDLL.NewProc("HidD_GetFeature")
	hidGetAttributes = hidDLL.NewProc("HidD_GetAttributes")
	hidGetPreparsed  = hidDLL.NewProc("HidD_GetPreparsedData")
	hidFreePreparsed = hidDLL.NewProc("HidD_FreePreparsedData")
	hidGetCaps       = hidDLL.NewProc("HidP_GetCaps")

	hidInterface = windows.GUID{Data1: 0x4d1e55b2, Data2: 0xf16f, Data3: 0x11cf,
		Data4: [8]byte{0x88, 0xcb, 0x00, 0x11, 0x11, 0x00, 0x00, 0x30}}
)

type hidAttributes struct {
	size              uint32
	vid, pid, version uint16
}

type hidCaps struct {
	usage, usagePage       uint16
	input, output, feature uint16
	_                      [27]uint16
}

const v5Report = 0xcc

// v5Packets are the feature reports that show ks, each length bytes long.
func v5Packets(ks []KeyColor, length int) [][]byte {
	packet := func(cmd ...byte) []byte {
		b := make([]byte, length)
		b[0] = v5Report
		copy(b[1:], cmd)
		return b
	}
	var ps [][]byte
	for len(ks) > 0 {
		p := packet(0x8c, 0x02)
		for pos := 4; pos+4 <= length && len(ks) > 0; pos += 4 {
			k := ks[0]
			ks = ks[1:]
			p[pos], p[pos+1], p[pos+2], p[pos+3] = byte(k.ID+1), k.R, k.G, k.B
		}
		ps = append(ps, p)
	}
	return append(ps, packet(0x8c, 0x13), packet(0x8b, 0x01, 0xff))
}

// openV5 opens the lighting interface of the keyboard.
func openV5(vid, pid int) (windows.Handle, int, error) {
	paths, err := hidPaths()
	if err != nil {
		return 0, 0, err
	}
	for _, path := range paths {
		p, err := windows.UTF16PtrFromString(path)
		if err != nil {
			continue
		}
		h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			continue
		}
		at := hidAttributes{size: uint32(unsafe.Sizeof(hidAttributes{}))}
		var prep uintptr
		if ok, _, _ := hidGetAttributes.Call(uintptr(h), uintptr(unsafe.Pointer(&at))); ok&0xff != 0 && int(at.vid) == vid && int(at.pid) == pid {
			if ok, _, _ := hidGetPreparsed.Call(uintptr(h), uintptr(unsafe.Pointer(&prep))); ok&0xff != 0 {
				var c hidCaps
				hidGetCaps.Call(prep, uintptr(unsafe.Pointer(&c)))
				hidFreePreparsed.Call(prep)
				if c.usage == v5Report && c.output == 0 && c.feature >= 8 {
					return h, int(c.feature), nil
				}
			}
		}
		windows.CloseHandle(h)
	}
	return 0, 0, errors.New("没有找到键盘的灯光接口")
}

func hidPaths() ([]string, error) {
	return windows.CM_Get_Device_Interface_List("", &hidInterface, windows.CM_GET_DEVICE_INTERFACE_LIST_PRESENT)
}

// streamV5 opens the keyboard and returns what shows colors on it.
func streamV5(d Device) (paint func([]KeyColor) error, closeDev func(), err error) {
	h, n, err := openV5(d.VID, d.PID)
	if err != nil {
		return nil, nil, err
	}
	send := func(p []byte) error {
		if ok, _, e := hidSetFeature.Call(uintptr(h), uintptr(unsafe.Pointer(&p[0])), uintptr(len(p))); ok&0xff == 0 {
			return fmt.Errorf("键盘拒绝了灯光数据：%w", e)
		}
		return nil
	}
	head := func(cmd byte) []byte { b := make([]byte, n); b[0], b[1] = v5Report, cmd; return b }
	paint = func(ks []KeyColor) error {
		if err := send(head(0x94)); err != nil { // reset
			return err
		}
		if err := send(head(0x93)); err != nil { // status, read to let it settle
			return err
		}
		st := head(0)
		hidGetFeature.Call(uintptr(h), uintptr(unsafe.Pointer(&st[0])), uintptr(n))
		for _, p := range v5Packets(ks, n) {
			if err := send(p); err != nil {
				return err
			}
		}
		return nil
	}
	return paint, func() { windows.CloseHandle(h) }, nil
}
