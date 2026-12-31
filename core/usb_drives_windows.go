package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	cfgmgr32                = windows.NewLazySystemDLL("cfgmgr32.dll")
	procInterfaceListSize   = cfgmgr32.NewProc("CM_Get_Device_Interface_List_SizeW")
	procInterfaceList       = cfgmgr32.NewProc("CM_Get_Device_Interface_ListW")
	procInterfaceProperty   = cfgmgr32.NewProc("CM_Get_Device_Interface_PropertyW")
	procLocateDevNode       = cfgmgr32.NewProc("CM_Locate_DevNodeW")
	procGetParent           = cfgmgr32.NewProc("CM_Get_Parent")
	procGetDeviceID         = cfgmgr32.NewProc("CM_Get_Device_IDW")
	procRequestDeviceEject  = cfgmgr32.NewProc("CM_Request_Device_EjectW")
	guidDevInterfaceDisk    = windows.GUID{Data1: 0x53f56307, Data2: 0xb6bf, Data3: 0x11d0, Data4: [8]byte{0x94, 0xf2, 0x00, 0xa0, 0xc9, 0x1e, 0xfb, 0x8b}}
	devpkeyDeviceInstanceID = devPropKey{windows.GUID{Data1: 0x78c34fc8, Data2: 0x104a, Data3: 0x4aca, Data4: [8]byte{0x9e, 0xa4, 0x52, 0x4d, 0x52, 0x99, 0x6e, 0x57}}, 256}
	errDeviceGone           = errors.New("设备已经不在了，可能已被拔出")
)

type devPropKey struct {
	fmtid windows.GUID
	pid   uint32
}

const (
	ioctlStorageQueryProperty   = 0x2D1400
	ioctlStorageGetDeviceNumber = 0x2D1080
	ioctlDiskGetGeometryEx      = 0x700A0
	ioctlVolumeGetDiskExtents   = 0x560000

	busTypeUSB = 7
)

// Volume 是设备上的一个分区；没有盘符的分区 Mount 为空。
type Volume struct {
	Mount  string `json:"mount"`
	Label  string `json:"label"`
	FS     string `json:"fs"`
	Total  uint64 `json:"total"`
	Free   uint64 `json:"free"`
	NTPath string `json:"-"` // 例如 \Device\HarddiskVolume5
	disks  []uint32
}

// Drive 是一次弹出操作影响的全部内容。多槽读卡器的几个磁盘
// 共用同一个 USB 父设备，会一起弹出，所以合并成一项。
type Drive struct {
	ID       string   `json:"id"` // USB 父设备的实例 ID
	Name     string   `json:"name"`
	Size     uint64   `json:"size"`
	Volumes  []Volume `json:"volumes"`
	IsSystem bool     `json:"isSystem"`
	HasSelf  bool     `json:"hasSelf"`
	disks    []uint32
}

func diskInterfaces() []string {
	guid := uintptr(unsafe.Pointer(&guidDevInterfaceDisk))
	for i := 0; i < 3; i++ { // 两次调用之间设备可能变化
		var n uint32
		if r, _, _ := procInterfaceListSize.Call(uintptr(unsafe.Pointer(&n)), guid, 0, 0); r != 0 || n < 2 {
			return nil
		}
		buf := make([]uint16, n)
		if r, _, _ := procInterfaceList.Call(guid, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(n), 0); r == 0 {
			return splitMulti(buf)
		}
	}
	return nil
}

func splitMulti(buf []uint16) []string {
	var out []string
	for len(buf) > 0 && buf[0] != 0 {
		s := windows.UTF16ToString(buf)
		out = append(out, s)
		n := 0
		for n < len(buf) && buf[n] != 0 {
			n++
		}
		if n+1 >= len(buf) {
			break
		}
		buf = buf[n+1:]
	}
	return out
}

func locate(id string) (uint32, error) {
	p, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return 0, err
	}
	var inst uint32
	if r, _, _ := procLocateDevNode.Call(uintptr(unsafe.Pointer(&inst)), uintptr(unsafe.Pointer(p)), 0); r != 0 {
		return 0, errDeviceGone
	}
	return inst, nil
}

// parentOfInterface 返回磁盘接口所属磁盘的父设备（USB 设备）实例 ID。
func parentOfInterface(path string) (string, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	var typ uint32
	buf := make([]uint16, 512)
	size := uint32(len(buf) * 2)
	if r, _, _ := procInterfaceProperty.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&devpkeyDeviceInstanceID)),
		uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0); r != 0 {
		return "", fmt.Errorf("CM_Get_Device_Interface_Property: 0x%x", r)
	}
	inst, err := locate(windows.UTF16ToString(buf))
	if err != nil {
		return "", err
	}
	var parent uint32
	if r, _, _ := procGetParent.Call(uintptr(unsafe.Pointer(&parent)), uintptr(inst), 0); r != 0 {
		return "", fmt.Errorf("CM_Get_Parent: 0x%x", r)
	}
	id := make([]uint16, 512)
	if r, _, _ := procGetDeviceID.Call(uintptr(parent), uintptr(unsafe.Pointer(&id[0])), uintptr(len(id)), 0); r != 0 {
		return "", fmt.Errorf("CM_Get_Device_ID: 0x%x", r)
	}
	return windows.UTF16ToString(id), nil
}

// openQuery 以零访问权限打开，只能查询属性：不需要管理员，也不会阻碍弹出。
func openQuery(path string) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
}

func ioctl(h windows.Handle, code uint32, in, out []byte) (int, error) {
	var n uint32
	var pin *byte
	if len(in) > 0 {
		pin = &in[0]
	}
	err := windows.DeviceIoControl(h, code, pin, uint32(len(in)), &out[0], uint32(len(out)), &n, nil)
	return int(n), err
}

func cstrAt(b []byte, off uint32) string {
	if off == 0 || int(off) >= len(b) {
		return ""
	}
	b = b[off:]
	for i, c := range b {
		if c == 0 {
			b = b[:i]
			break
		}
	}
	return strings.TrimSpace(string(b))
}

type diskInfo struct {
	number uint32
	name   string
	bus    uint32
	size   uint64
}

func queryDisk(path string) (d diskInfo, err error) {
	h, err := openQuery(path)
	if err != nil {
		return d, err
	}
	defer windows.CloseHandle(h)

	buf := make([]byte, 1024)
	n, err := ioctl(h, ioctlStorageQueryProperty, make([]byte, 12), buf)
	if err != nil || n < 32 {
		return d, fmt.Errorf("查询磁盘属性失败: %v", err)
	}
	b := buf[:n]
	d.bus = binary.LittleEndian.Uint32(b[28:])
	d.name = strings.TrimSpace(cstrAt(b, binary.LittleEndian.Uint32(b[12:])) + " " + cstrAt(b, binary.LittleEndian.Uint32(b[16:])))

	num := make([]byte, 12)
	if _, err = ioctl(h, ioctlStorageGetDeviceNumber, nil, num); err != nil {
		return d, err
	}
	d.number = binary.LittleEndian.Uint32(num[4:])

	geo := make([]byte, 256)
	if n, e := ioctl(h, ioctlDiskGetGeometryEx, nil, geo); e == nil && n >= 32 {
		d.size = binary.LittleEndian.Uint64(geo[24:]) // 空读卡器会失败，容量保持 0
	}
	return d, nil
}

func listVolumes(want map[uint32]bool) []Volume {
	var out []Volume
	buf := make([]uint16, windows.MAX_PATH)
	find, err := windows.FindFirstVolume(&buf[0], uint32(len(buf)))
	if err != nil {
		return nil
	}
	defer windows.FindVolumeClose(find)
	for {
		if v, ok := queryVolume(windows.UTF16ToString(buf), want); ok {
			out = append(out, v)
		}
		if windows.FindNextVolume(find, &buf[0], uint32(len(buf))) != nil {
			break
		}
	}
	return out
}

func queryVolume(guidPath string, want map[uint32]bool) (v Volume, ok bool) {
	h, err := openQuery(strings.TrimSuffix(guidPath, `\`))
	if err != nil {
		return v, false
	}
	ext := make([]byte, 8+24*32)
	n, err := ioctl(h, ioctlVolumeGetDiskExtents, nil, ext)
	windows.CloseHandle(h)
	if err != nil || n < 8 {
		return v, false
	}
	hit := false
	for i, c := 0, int(binary.LittleEndian.Uint32(ext)); i < c && 8+24*(i+1) <= n; i++ {
		d := binary.LittleEndian.Uint32(ext[8+24*i:])
		v.disks = append(v.disks, d)
		hit = hit || want[d]
	}
	if !hit {
		return v, false
	}

	gp, _ := windows.UTF16PtrFromString(guidPath)
	dev, _ := windows.UTF16PtrFromString(strings.TrimSuffix(strings.TrimPrefix(guidPath, `\\?\`), `\`))
	target := make([]uint16, 1024)
	if _, err := windows.QueryDosDevice(dev, &target[0], uint32(len(target))); err == nil {
		v.NTPath = windows.UTF16ToString(target)
	}
	names := make([]uint16, 4096)
	var got uint32
	if windows.GetVolumePathNamesForVolumeName(gp, &names[0], uint32(len(names)), &got) == nil {
		if list := splitMulti(names); len(list) > 0 {
			v.Mount = list[0]
		}
	}
	label, fs := make([]uint16, 261), make([]uint16, 261)
	if windows.GetVolumeInformation(gp, &label[0], 261, nil, nil, nil, &fs[0], 261) == nil {
		v.Label, v.FS = windows.UTF16ToString(label), windows.UTF16ToString(fs)
	}
	var free, total, totalFree uint64
	if windows.GetDiskFreeSpaceEx(gp, &free, &total, &totalFree) == nil {
		v.Total, v.Free = total, totalFree
	}
	return v, true
}

func listDrives() []Drive {
	byID := map[string]*Drive{}
	want := map[uint32]bool{}
	for _, path := range diskInterfaces() {
		d, err := queryDisk(path)
		if err != nil || d.bus != busTypeUSB {
			continue
		}
		id, err := parentOfInterface(path)
		if err != nil {
			continue
		}
		dev := byID[id]
		if dev == nil {
			dev = &Drive{ID: id, Name: d.name, Volumes: []Volume{}}
			byID[id] = dev
		}
		dev.Size += d.size
		dev.disks = append(dev.disks, d.number)
		want[d.number] = true
	}
	if len(want) == 0 {
		return []Drive{}
	}

	win, _ := windows.GetWindowsDirectory()
	exe, _ := os.Executable()
	vols := listVolumes(want)
	out := []Drive{}
	for _, dev := range byID {
		for _, v := range vols {
			if !intersects(v.disks, dev.disks) {
				continue
			}
			dev.Volumes = append(dev.Volumes, v)
			dev.IsSystem = dev.IsSystem || under(win, v.Mount)
			dev.HasSelf = dev.HasSelf || under(exe, v.Mount)
		}
		sort.Slice(dev.Volumes, func(i, j int) bool {
			a, b := dev.Volumes[i].Mount, dev.Volumes[j].Mount
			if (a == "") != (b == "") {
				return a != ""
			}
			return a < b
		})
		if dev.Name == "" {
			dev.Name = "USB 存储设备"
		}
		out = append(out, *dev)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func intersects(a, b []uint32) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

func findDrive(id string) (Drive, error) {
	for _, d := range listDrives() {
		if d.ID == id {
			return d, nil
		}
	}
	return Drive{}, errDeviceGone
}

// under 判断 path 是否位于目录 root 之内（或就是它），不区分大小写。
func under(path, root string) bool {
	root = strings.TrimSuffix(root, `\`)
	if root == "" || len(path) < len(root) || !strings.EqualFold(path[:len(root)], root) {
		return false
	}
	return len(path) == len(root) || path[len(root)] == '\\'
}

// fingerprint 用来廉价地发现插拔，不会访问磁盘，不会唤醒休眠的硬盘。
func fingerprint() string {
	mask, _ := windows.GetLogicalDrives()
	return fmt.Sprintf("%x|%s", mask, strings.Join(diskInterfaces(), "|"))
}
