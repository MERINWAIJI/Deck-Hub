package main

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var vetoReasons = map[uint32]string{
	1:  "旧式设备不支持弹出",
	2:  "设备正在关闭中",
	3:  "有程序拒绝了弹出",
	4:  "有系统服务拒绝了弹出",
	5:  "还有文件或程序正在使用它",
	6:  "还有文件或程序正在使用它",
	7:  "驱动程序拒绝了弹出",
	8:  "设备驱动拒绝了弹出",
	9:  "系统电源状态不允许弹出",
	10: "设备不支持弹出",
	11: "旧式驱动不支持弹出",
	12: "权限不足，请以管理员身份重启后再试",
}

func eject(id string) error {
	dev, err := findDrive(id)
	if err != nil {
		return err
	}
	if dev.IsSystem {
		return errors.New("Windows 正运行在这个设备上，不能弹出")
	}
	if dev.HasSelf {
		return errors.New("本程序就在这个设备上运行。请先把它复制到电脑里，再从电脑里打开")
	}
	began := time.Now()
	for try := 0; ; try++ {
		if err = requestEject(id); err == nil {
			return nil
		}
		if try == 2 {
			break
		}
		time.Sleep(600 * time.Millisecond) // 杀毒软件等短暂占用往往马上就放开
	}
	if who := blockers(time.Since(began)); len(who) > 0 {
		return fmt.Errorf("%w：%s", err, strings.Join(who, "、"))
	}
	return err
}

func requestEject(id string) error {
	inst, err := locate(id)
	if err != nil {
		return err
	}
	var veto uint32
	name := make([]uint16, windows.MAX_PATH)
	r, _, _ := procRequestDeviceEject.Call(uintptr(inst), uintptr(unsafe.Pointer(&veto)),
		uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)), 0)
	if r == 0 && veto == 0 {
		return nil
	}
	if s := vetoReasons[veto]; s != "" {
		return errors.New(s)
	}
	if r == 0x33 { // CR_ACCESS_DENIED
		return errors.New(vetoReasons[12])
	}
	return fmt.Errorf("系统拒绝弹出（错误 0x%X）", r)
}

// blockers 从系统日志读取刚才阻止弹出的进程（Kernel-PnP 事件 225）。
// 不需要管理员就能读到，可以补上句柄扫描因权限漏掉的进程。
func blockers(within time.Duration) []string {
	time.Sleep(300 * time.Millisecond) // 等日志写入
	q := fmt.Sprintf("*[System[Provider[@Name='Microsoft-Windows-Kernel-PnP'] and (EventID=225) and TimeCreated[timediff(@SystemTime) <= %d]]]",
		within.Milliseconds()+1500)
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return nil
	}
	cmd := exec.Command(filepath.Join(sys, "wevtutil.exe"), "qe", "System", "/q:"+q, "/f:xml", "/c:10", "/rd:true")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return parseBlockers(string(out))
}

func parseBlockers(s string) []string {
	var out []string
	seen := map[string]bool{}
	dec := xml.NewDecoder(strings.NewReader(s))
	for {
		var ev struct {
			Data []struct {
				Name  string `xml:"Name,attr"`
				Value string `xml:",chardata"`
			} `xml:"EventData>Data"`
		}
		if err := dec.Decode(&ev); err != nil {
			if err != io.EOF {
				return out
			}
			return out
		}
		var pid, name string
		for _, d := range ev.Data {
			switch d.Name {
			case "ProcessId":
				pid = d.Value
			case "ProcessName":
				name = d.Value
			}
		}
		if pid == "" {
			continue
		}
		label := fmt.Sprintf("%s (PID %s)", name[strings.LastIndex(name, `\`)+1:], pid)
		if !seen[label] {
			seen[label] = true
			out = append(out, label)
		}
	}
}
