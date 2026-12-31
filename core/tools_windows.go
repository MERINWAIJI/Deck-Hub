package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// cli runs the alien-tools command-line programs in dir, one at a time:
// two at once would talk to the same hardware.
type cli struct {
	mu  sync.Mutex
	dir string

	meter powerMeter
}

func (c *cli) Dir() string { c.mu.Lock(); defer c.mu.Unlock(); return c.dir }

func (c *cli) Fan(args ...string) (string, error) {
	return c.run("alienfan-cli.exe", 20*time.Second, args)
}

func (c *cli) RGB(args ...string) (string, error) {
	return c.run("alienrgb-cli.exe", 60*time.Second, args)
}

// Paint shows ks on d.
func (c *cli) Paint(d Device, ks []KeyColor) error {
	if d.API == 5 {
		c.mu.Lock()
		defer c.mu.Unlock()
		paint, closeDev, err := streamV5(d)
		if err != nil {
			return err
		}
		defer closeDev()
		return paint(ks)
	}
	out, err := c.RGB(colorArgs(d, ks)...)
	if err == nil && !strings.Contains(out, "Done.") {
		err = errors.New("灯光工具没有完成：" + lastLine(out))
	}
	return err
}

// Stream opens d for frames of colors in quick succession. It does not hold
// up the fan tool, which other hardware answers.
func (c *cli) Stream(d Device) (func([]KeyColor) error, func(), error) {
	if d.API != 5 {
		return nil, nil, errors.New("这个设备不支持逐帧动效")
	}
	return streamV5(d)
}

func (c *cli) run(name string, limit time.Duration, args []string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dir == "" {
		return "", errors.New("程序里缺少 alien-tools 组件，请重新安装")
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(c.dir, name), args...)
	cmd.Dir = c.dir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	text := strings.ToValidUTF8(out.String(), "?")
	switch {
	case ctx.Err() != nil:
		return text, fmt.Errorf("%s 超时没有响应", name)
	case errors.Is(err, windows.ERROR_ELEVATION_REQUIRED):
		return text, errors.New("需要管理员权限")
	case err != nil && out.Len() == 0:
		return text, fmt.Errorf("无法运行 %s：%w", name, err)
	}
	return text, nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// config is what the app keeps between runs.
type config struct {
	NetworkHistory bool       `json:"networkHistory,omitempty"`
	Network        bool       `json:"network,omitempty"`
	Night          bool       `json:"night,omitempty"`
	Look           *savedLook `json:"look,omitempty"`
	Limit          int        `json:"limit,omitempty"` // of the CPU, in watts
	Tabs           []string   `json:"tabs,omitempty"`  // the pages in their order

	Boost boost `json:"boost,omitzero"`
}

func configPath() string {
	d, _ := os.UserConfigDir()
	return filepath.Join(d, "deck-hub", "config.json")
}

// loadConfig reads the settings. Without a file, or with a broken one, it
// is as if there were none.
func loadConfig() config {
	var c config
	b, err := os.ReadFile(configPath())
	if err != nil || json.Unmarshal(b, &c) != nil {
		return config{}
	}
	return c
}

var configMu sync.Mutex

// changeConfig changes the settings and writes them in one step, so that
// a computer turned off meanwhile leaves the old ones or the new ones.
func changeConfig(change func(*config)) error {
	configMu.Lock()
	defer configMu.Unlock()
	c := loadConfig()
	change(&c)
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	path := configPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path+".new", b, 0o644); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

// powerCodes returns the raw codes of the power modes alien-tools has seen
// on this machine, which it keeps in the registry. Read only.
func powerCodes() []int {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Alienfan\Powers`, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()
	names, _ := k.ReadValueNames(-1)
	var codes []int
	for _, n := range names {
		if v, ok := strings.CutPrefix(n, "Power-"); ok {
			codes = append(codes, atoi(v))
		}
	}
	sort.Ints(codes)
	return codes
}

func isAdmin() bool { return windows.GetCurrentProcessToken().IsElevated() }

// rivals lists running programs that also control the fans or lights.
func rivals() []string {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	known := []string{"alienfan-gui.exe", "alienrgb-gui.exe", "alienfx-gui.exe", "awcc.exe", "alien deck.exe"}
	var found []string
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		name := strings.ToLower(windows.UTF16ToString(e.ExeFile[:]))
		if indexOfString(known, name) >= 0 && indexOfString(found, name) < 0 {
			found = append(found, name)
		}
	}
	return found
}

func indexOfString(xs []string, x string) int {
	for i, v := range xs {
		if v == x {
			return i
		}
	}
	return -1
}

// ownTools is the folder of alien-tools that comes with the app.
func ownTools() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(exe), "alien-tools")
}

// firstLook is the look kept by this app or, before it kept any, by
// Alien Deck, which this app takes over from.
func firstLook() *savedLook {
	if l := loadConfig().Look; l != nil {
		return l
	}
	d, _ := os.UserConfigDir()
	var old config
	b, err := os.ReadFile(filepath.Join(d, "alien-deck", "config.json"))
	if err != nil || json.Unmarshal(b, &old) != nil {
		return nil
	}
	return old.Look
}

// relaunchAsAdmin starts host again through Windows' own elevation prompt,
// which the user accepts or refuses. The new one waits for pid to exit.
func relaunchAsAdmin(host string, pid int) error {
	err := windows.ShellExecute(0, windows.StringToUTF16Ptr("runas"), windows.StringToUTF16Ptr(host),
		windows.StringToUTF16Ptr(fmt.Sprintf("--after %d", pid)),
		windows.StringToUTF16Ptr(filepath.Dir(host)), windows.SW_SHOWNORMAL)
	if errors.Is(err, windows.ERROR_CANCELLED) {
		return errors.New("已取消授权")
	}
	return err
}
