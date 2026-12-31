package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ntdll                 = windows.NewLazySystemDLL("ntdll.dll")
	procNtQueryObject     = ntdll.NewProc("NtQueryObject")
	kernel32              = windows.NewLazySystemDLL("kernel32.dll")
	procIsProcessCritical = kernel32.NewProc("IsProcessCritical")
	procPostMessage       = user32.NewProc("PostMessageW")
	procGetWindow         = user32.NewProc("GetWindow")
)

const maxFilesPerHolder = 100

// Holder 是一个正在占用设备的进程。
type Holder struct {
	PID        uint32   `json:"pid"`
	Created    string   `json:"created"` // 启动时间，和 PID 一起确认没有认错进程
	Name       string   `json:"name"`
	Path       string   `json:"path"`
	Files      []string `json:"files"`
	Handles    int      `json:"handles"`
	Loaded     bool     `json:"loaded"` // 程序本体或 DLL 就在 U 盘上，只能结束进程
	HasWindow  bool     `json:"hasWindow"`
	CanRelease bool     `json:"canRelease"`
	CanKill    bool     `json:"canKill"`
}

type ScanResult struct {
	Holders []Holder `json:"holders"`
	Denied  int      `json:"denied"` // 权限不足、没能检查的进程数
}

type handleEntry struct {
	Object        uintptr
	PID           uintptr
	Handle        uintptr
	GrantedAccess uint32
	Trace         uint16
	TypeIndex     uint16
	Attributes    uint32
	Reserved      uint32
}

// 这些进程绝不触碰：断开它们的句柄可能让系统直接崩溃。
var untouchable = map[string]bool{
	"system": true, "registry": true, "smss.exe": true, "csrss.exe": true, "wininit.exe": true,
	"winlogon.exe": true, "services.exe": true, "lsass.exe": true, "lsaiso.exe": true,
	"memory compression": true, "secure system": true,
}

// 这些进程可以断开句柄，但不能结束。
var unkillable = map[string]bool{
	"svchost.exe": true, "explorer.exe": true, "dwm.exe": true, "fontdrvhost.exe": true, "msmpeng.exe": true,
	"sihost.exe": true, "ctfmon.exe": true,
}

// fileHandles 返回系统里所有文件类型的句柄，按进程分组。
func fileHandles() (map[uint32][]uintptr, error) {
	// 打开一个已知文件，借它的句柄得知 File 类型在本机的编号。
	probe, err := os.Open(os.DevNull)
	if err != nil {
		return nil, err
	}
	defer probe.Close()

	const systemExtendedHandleInformation = 64
	size := uint32(16 << 20)
	var buf []uintptr
	for {
		buf = make([]uintptr, size/uint32(unsafe.Sizeof(uintptr(0))))
		var need uint32
		err := windows.NtQuerySystemInformation(systemExtendedHandleInformation, unsafe.Pointer(&buf[0]), size, &need)
		if err == nil {
			break
		}
		if !errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) || size > 1<<30 {
			return nil, fmt.Errorf("读取系统句柄表失败: %w", err)
		}
		size = max(size*2, need+need/4)
	}
	entries := unsafe.Slice((*handleEntry)(unsafe.Pointer(&buf[2])), int(buf[0]))

	self := uintptr(os.Getpid())
	fileType := -1
	for i := range entries {
		if entries[i].PID == self && entries[i].Handle == probe.Fd() {
			fileType = int(entries[i].TypeIndex)
			break
		}
	}
	if fileType < 0 {
		return nil, errors.New("无法识别文件句柄类型")
	}
	out := map[uint32][]uintptr{}
	for i := range entries {
		if int(entries[i].TypeIndex) == fileType {
			pid := uint32(entries[i].PID)
			out[pid] = append(out[pid], entries[i].Handle)
		}
	}
	runtime.KeepAlive(buf)
	return out, nil
}

// namer 查询句柄对应的路径。个别管道句柄会让查询永久卡住，
// 所以放在独立线程里做，超时就弃用该线程；扫描跑在子进程里，退出时一并清理。
type namer struct {
	req chan windows.Handle
	res chan string
}

func (n *namer) start() {
	req, res := make(chan windows.Handle), make(chan string, 1)
	n.req, n.res = req, res
	go func() {
		runtime.LockOSThread()
		buf := make([]uintptr, 8192)
		for h := range req {
			res <- objectName(h, buf)
		}
	}()
}

// name 在超时时返回 ok=false，此时句柄 h 仍被卡住的线程使用，不能关闭。
func (n *namer) name(h windows.Handle) (string, bool) {
	if n.req == nil {
		n.start()
	}
	n.req <- h
	select {
	case s := <-n.res:
		return s, true
	case <-time.After(200 * time.Millisecond):
		n.start()
		return "", false
	}
}

func objectName(h windows.Handle, buf []uintptr) string {
	if t, _ := windows.GetFileType(h); t != windows.FILE_TYPE_DISK {
		return ""
	}
	var n uint32
	const objectNameInformation = 1
	r, _, _ := procNtQueryObject.Call(uintptr(h), objectNameInformation, uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf))*unsafe.Sizeof(buf[0]), uintptr(unsafe.Pointer(&n)))
	if r != 0 {
		return ""
	}
	return (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0])).String()
}

// friendly 把 \Device\HarddiskVolumeN\x 换成 F:\x；不在设备上则 ok=false。
func friendly(nt string, vols []Volume) (string, bool) {
	for _, v := range vols {
		if under(nt, v.NTPath) {
			rest := nt[len(v.NTPath):]
			switch {
			case rest == "":
				return strings.TrimSuffix(v.Mount, `\`) + "（整个分区）", true
			case v.Mount == "":
				return "（无盘符分区）" + rest, true
			}
			return strings.TrimSuffix(v.Mount, `\`) + rest, true
		}
	}
	return "", false
}

// eachHandle 对 pid 中每个落在 vols 上的句柄调用 fn。
func eachHandle(proc windows.Handle, handles []uintptr, vols []Volume, n *namer, fn func(src windows.Handle, path string)) {
	for _, hv := range handles {
		var dup windows.Handle
		if windows.DuplicateHandle(proc, windows.Handle(hv), windows.CurrentProcess(), &dup, 0, false, windows.DUPLICATE_SAME_ACCESS) != nil {
			continue
		}
		nt, ok := n.name(dup)
		if !ok {
			continue
		}
		windows.CloseHandle(dup)
		if nt == "" {
			continue
		}
		if p, hit := friendly(nt, vols); hit {
			fn(windows.Handle(hv), p)
		}
	}
}

func scan(vols []Volume) (ScanResult, error) {
	res := ScanResult{Holders: []Holder{}}
	table, err := fileHandles()
	if err != nil {
		return res, err
	}
	names := processNames()
	windowed := windowedPIDs()
	self := uint32(os.Getpid())
	parent := uint32(os.Getppid())
	n := &namer{}
	for pid, name := range names {
		if pid == 0 || pid == self {
			continue
		}
		h := Holder{PID: pid, Name: name, Files: []string{}}
		seen := map[string]bool{}
		add := func(p string) {
			if !seen[p] {
				seen[p] = true
				if len(h.Files) < maxFilesPerHolder {
					h.Files = append(h.Files, p)
				}
			}
		}
		proc, err := windows.OpenProcess(windows.PROCESS_DUP_HANDLE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err != nil {
			res.Denied++
			// 拿不到句柄时，至少看看程序本体是不是在 U 盘上。
			proc, err = windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
			if err != nil {
				continue
			}
		} else {
			eachHandle(proc, table[pid], vols, n, func(_ windows.Handle, p string) {
				h.Handles++
				add(p)
			})
		}
		h.Path = imagePath(proc)
		for _, m := range append(modulePaths(pid), h.Path) {
			for _, v := range vols {
				if under(m, v.Mount) {
					h.Loaded = true
					add(m)
				}
			}
		}
		if h.Handles > 0 || h.Loaded {
			lower := strings.ToLower(name)
			h.Created = createdAt(proc)
			h.HasWindow = windowed[pid] && !unkillable[lower]
			safe := !untouchable[lower] && pid > 4 && pid != parent
			h.CanRelease = safe && h.Handles > 0
			h.CanKill = safe && !unkillable[lower] && !isCritical(proc)
			sort.Strings(h.Files)
			res.Holders = append(res.Holders, h)
		}
		windows.CloseHandle(proc)
	}
	sort.Slice(res.Holders, func(i, j int) bool {
		a, b := res.Holders[i], res.Holders[j]
		if !strings.EqualFold(a.Name, b.Name) {
			return strings.ToLower(a.Name) < strings.ToLower(b.Name)
		}
		return a.PID < b.PID
	})
	return res, nil
}

// release 关闭目标进程里指向 vols 的句柄，进程本身继续运行。
func release(pid uint32, created string, vols []Volume) (int, error) {
	proc, name, err := openChecked(pid, created, windows.PROCESS_DUP_HANDLE)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(proc)
	if untouchable[strings.ToLower(name)] {
		return 0, fmt.Errorf("%s 是系统关键进程，不能断开它的占用", name)
	}
	table, err := fileHandles()
	if err != nil {
		return 0, err
	}
	closed, failed := 0, 0
	eachHandle(proc, table[pid], vols, &namer{}, func(src windows.Handle, _ string) {
		var dup windows.Handle
		if windows.DuplicateHandle(proc, src, windows.CurrentProcess(), &dup, 0, false, windows.DUPLICATE_CLOSE_SOURCE|windows.DUPLICATE_SAME_ACCESS) != nil {
			failed++
			return
		}
		windows.CloseHandle(dup)
		closed++
	})
	if failed > 0 {
		return closed, fmt.Errorf("%s 还有 %d 个占用断不开", name, failed)
	}
	return closed, nil
}

// openChecked 打开进程，并用启动时间确认 PID 没有被别的进程重用。
func openChecked(pid uint32, created string, access uint32) (windows.Handle, string, error) {
	if pid <= 4 || pid == uint32(os.Getpid()) {
		return 0, "", errors.New("不能操作这个进程")
	}
	proc, err := windows.OpenProcess(access|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return 0, "", errors.New("权限不足，请以管理员身份重启后再试")
		}
		return 0, "", errors.New("进程已经退出")
	}
	if created == "" || createdAt(proc) != created {
		windows.CloseHandle(proc)
		return 0, "", errors.New("进程已经变化，请重新扫描")
	}
	return proc, filepath.Base(imagePath(proc)), nil
}

func kill(pid uint32, created string) error {
	proc, name, err := openChecked(pid, created, windows.PROCESS_TERMINATE|windows.SYNCHRONIZE)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(proc)
	if l := strings.ToLower(name); untouchable[l] || unkillable[l] || isCritical(proc) {
		return fmt.Errorf("%s 是系统进程，不能结束", name)
	}
	if err := windows.TerminateProcess(proc, 1); err != nil {
		return fmt.Errorf("结束 %s 失败: %w", name, err)
	}
	if ev, _ := windows.WaitForSingleObject(proc, 5000); ev != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("%s 没有在 5 秒内退出", name)
	}
	return nil
}

// closeGently 相当于点击窗口的关闭按钮，程序有机会提示保存。
func closeGently(pid uint32, created string) error {
	proc, name, err := openChecked(pid, created, windows.SYNCHRONIZE)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(proc)
	if l := strings.ToLower(name); untouchable[l] || unkillable[l] {
		return fmt.Errorf("%s 是系统进程，不能关闭", name)
	}
	const wmClose = 0x10
	sent := 0
	for _, w := range topWindows() {
		if w.pid == pid {
			if r, _, _ := procPostMessage.Call(uintptr(w.hwnd), wmClose, 0, 0); r != 0 {
				sent++
			}
		}
	}
	if sent == 0 {
		return fmt.Errorf("%s 没有可以关闭的窗口", name)
	}
	if ev, _ := windows.WaitForSingleObject(proc, 6000); ev != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("%s 还没退出，看看它是不是在等你保存文件", name)
	}
	return nil
}

func processNames() map[uint32]string {
	out := map[uint32]string{}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return out
	}
	defer windows.CloseHandle(snap)
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		out[e.ProcessID] = windows.UTF16ToString(e.ExeFile[:])
	}
	return out
}

func modulePaths(pid uint32) []string {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPMODULE|windows.TH32CS_SNAPMODULE32, pid)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	var out []string
	e := windows.ModuleEntry32{Size: uint32(unsafe.Sizeof(windows.ModuleEntry32{}))}
	for err = windows.Module32First(snap, &e); err == nil; err = windows.Module32Next(snap, &e) {
		out = append(out, windows.UTF16ToString(e.ExePath[:]))
	}
	return out
}

func imagePath(proc windows.Handle) string {
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(proc, 0, &buf[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

func createdAt(proc windows.Handle) string {
	var c, e, k, u windows.Filetime
	if windows.GetProcessTimes(proc, &c, &e, &k, &u) != nil {
		return ""
	}
	return fmt.Sprint(c.Nanoseconds())
}

func isCritical(proc windows.Handle) bool {
	var v int32
	r, _, _ := procIsProcessCritical.Call(uintptr(proc), uintptr(unsafe.Pointer(&v)))
	return r != 0 && v != 0
}

type topWindow struct {
	hwnd windows.HWND
	pid  uint32
}

// 回调只创建一次：系统对回调数量有上限。
var enumWindowsCallback = syscall.NewCallback(func(hwnd windows.HWND, param uintptr) uintptr {
	list := *(**[]topWindow)(unsafe.Pointer(&param))
	const gwOwner = 4
	if owner, _, _ := procGetWindow.Call(uintptr(hwnd), gwOwner); owner == 0 && windows.IsWindowVisible(hwnd) {
		var pid uint32
		windows.GetWindowThreadProcessId(hwnd, &pid)
		*list = append(*list, topWindow{hwnd, pid})
	}
	return 1
})

func topWindows() []topWindow {
	list := new([]topWindow)
	windows.EnumWindows(enumWindowsCallback, unsafe.Pointer(list))
	return *list
}

func windowedPIDs() map[uint32]bool {
	out := map[uint32]bool{}
	for _, w := range topWindows() {
		out[w.pid] = true
	}
	return out
}
