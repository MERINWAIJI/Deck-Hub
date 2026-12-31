package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// loginState is whether the app starts when the user logs in, and whether
// it then runs as administrator, which the fans need.
type loginState struct {
	On    bool `json:"on"`
	Admin bool `json:"admin"`
}

// starter keeps a loginState for the logins to come.
type starter interface {
	State() loginState
	Set(loginState) error
}

type demoStarter struct{ st loginState }

func (d *demoStarter) State() loginState         { return d.st }
func (d *demoStarter) Set(want loginState) error { d.st = want; return nil }

// windowsStarter uses the user's Run entry for a start with normal rights.
// Windows starts no program as administrator from there, so for that it
// makes a scheduled task, as alienfan-gui does.
type windowsStarter struct{ host string }

const (
	taskName    = "Deck Hub"
	runKey      = `Software\Microsoft\Windows\CurrentVersion\Run`
	approvedKey = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
)

func (w windowsStarter) State() loginState {
	// A task of a copy elsewhere, or one turned off, does not count.
	out, err := schtasks("/Query", "/TN", taskName, "/XML")
	if err == nil && strings.Contains(out, escapeXML(w.host)) && !strings.Contains(out, "<Enabled>false</Enabled>") {
		return loginState{On: true, Admin: true}
	}
	return loginState{On: w.runs()}
}

func (w windowsStarter) command() string { return `"` + w.host + `" --tray` }

// runs reports whether the Run entry is there and not turned off in the
// Task Manager, which marks it with an odd first byte.
func (w windowsStarter) runs() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	if v, _, err := k.GetStringValue(taskName); err != nil || !strings.EqualFold(v, w.command()) {
		return false
	}
	a, err := registry.OpenKey(registry.CURRENT_USER, approvedKey, registry.QUERY_VALUE)
	if err != nil {
		return true
	}
	defer a.Close()
	b, _, err := a.GetBinaryValue(taskName)
	return err != nil || len(b) == 0 || b[0]&1 == 0
}

func (w windowsStarter) setRun(on bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if a, err := registry.OpenKey(registry.CURRENT_USER, approvedKey, registry.SET_VALUE); err == nil {
		a.DeleteValue(taskName)
		a.Close()
	}
	if on {
		return k.SetStringValue(taskName, w.command())
	}
	if err := k.DeleteValue(taskName); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

func (w windowsStarter) Set(want loginState) error {
	if want.On && want.Admin {
		if err := w.addTask(); err != nil {
			return err
		}
		return w.setRun(false) // the task is enough
	}
	if _, err := schtasks("/Query", "/TN", taskName); err == nil {
		if !isAdmin() {
			return errors.New("现在的自动启动带管理员权限，先以管理员身份重新启动才能改")
		}
		if out, err := schtasks("/Delete", "/TN", taskName, "/F"); err != nil {
			return fmt.Errorf("计划任务没有删掉：%s", lastLine(out))
		}
	}
	return w.setRun(want.On)
}

func (w windowsStarter) addTask() error {
	if !isAdmin() {
		return errors.New("先以管理员身份重新启动，才能打开这一项")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	// Only administrators can change a file of theirs in this folder, and
	// so what will run with their rights.
	win, err := windows.GetWindowsDirectory()
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Join(win, "Temp"), "deck-hub-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	text := bytes.NewBuffer([]byte{0xff, 0xfe}) // UTF-16, as schtasks reads it
	for _, u := range utf16.Encode([]rune(taskXML(w.host, user.User.Sid.String()))) {
		text.Write([]byte{byte(u), byte(u >> 8)})
	}
	_, err = f.Write(text.Bytes())
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if out, err := schtasks("/Create", "/TN", taskName, "/XML", f.Name(), "/F"); err != nil {
		return fmt.Errorf("计划任务没有建成：%s", lastLine(out))
	}
	return nil
}

// taskXML is a task that starts exe in the tray, as administrator, when
// the user with the SID user logs in. By default Windows would not start
// it on battery, would end it when the power is unplugged, and after three
// days, and would run it at a low priority.
func taskXML(exe, user string) string {
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>登录后以管理员权限启动 Deck Hub。可以在它的“设置”里关掉。</Description>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <UserId>` + user + `</UserId>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>` + user + `</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>HighestAvailable</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>5</Priority>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>` + escapeXML(exe) + `</Command>
      <Arguments>--tray</Arguments>
    </Exec>
  </Actions>
</Task>
`
}

func escapeXML(text string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(text))
	return b.String()
}

// schtasks runs Windows' own tool for scheduled tasks and returns what it
// printed, which is in the console's code page.
func schtasks(args ...string) (string, error) {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(filepath.Join(sys, "schtasks.exe"), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.CombinedOutput()
	return oemText(out), err
}

func oemText(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	const oem = 1 // CP_OEMCP
	u := make([]uint16, len(b))
	n, err := windows.MultiByteToWideChar(oem, 0, &b[0], int32(len(b)), &u[0], int32(len(u)))
	if err != nil {
		return string(b)
	}
	return windows.UTF16ToString(u[:n])
}
