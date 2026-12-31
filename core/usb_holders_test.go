package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// 测试程序以这个环境变量重新启动自己，充当“占用文件的程序”。
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == workerFlag {
		worker(os.Args[2:], os.Stdout)
		os.Exit(0)
	}
	if p := os.Getenv("HOLD_FILE"); p != "" {
		f, err := os.OpenFile(p, os.O_RDWR, 0)
		if err != nil {
			fmt.Println("error", err)
			os.Exit(1)
		}
		fmt.Println("ready")
		bufio.NewReader(os.Stdin).ReadString('\n')
		_, err = f.WriteString("x")
		fmt.Println("write-failed", err != nil)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeVolume 把临时目录当成一个“分区”，这样测试不需要真 U 盘。
func fakeVolume(t *testing.T, dir string) []Volume {
	t.Helper()
	drive, rest := dir[:2], dir[2:]
	p, _ := windows.UTF16PtrFromString(drive)
	buf := make([]uint16, 1024)
	if _, err := windows.QueryDosDevice(p, &buf[0], 1024); err != nil {
		t.Fatal(err)
	}
	return []Volume{{Mount: dir + `\`, NTPath: windows.UTF16ToString(buf) + rest}}
}

type holderProc struct {
	cmd *exec.Cmd
	in  interface{ Write([]byte) (int, error) }
	out *bufio.Reader
}

func startHolder(t *testing.T) (holderProc, []Volume, string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "春日影.txt")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "HOLD_FILE="+file)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	r := bufio.NewReader(out)
	if s, _ := r.ReadString('\n'); strings.TrimSpace(s) != "ready" {
		t.Fatalf("占用程序没有就绪: %q", s)
	}
	return holderProc{cmd, in, r}, fakeVolume(t, dir), file
}

func find(t *testing.T, vols []Volume, pid int) *Holder {
	t.Helper()
	res, err := scan(vols)
	if err != nil {
		t.Fatal(err)
	}
	for i := range res.Holders {
		if int(res.Holders[i].PID) == pid {
			return &res.Holders[i]
		}
	}
	return nil
}

func TestScanAndRelease(t *testing.T) {
	p, vols, file := startHolder(t)
	pid := p.cmd.Process.Pid
	h := find(t, vols, pid)
	if h == nil {
		t.Fatal("没有找到占用进程")
	}
	if len(h.Files) != 1 || h.Files[0] != file || !h.CanRelease || !h.CanKill {
		t.Fatalf("占用信息不对: %+v", h)
	}
	if _, err := release(uint32(pid), "1", vols); err == nil {
		t.Fatal("启动时间不符时应当拒绝")
	}
	if n, err := release(uint32(pid), h.Created, vols); err != nil || n != 1 {
		t.Fatalf("release = %d, %v", n, err)
	}
	if find(t, vols, pid) != nil {
		t.Fatal("解除后仍显示占用")
	}
	p.in.Write([]byte("\n")) // 进程应当还活着，只是文件写不进去了
	if s, _ := p.out.ReadString('\n'); strings.TrimSpace(s) != "write-failed true" {
		t.Fatalf("进程没有存活或文件仍可写: %q", s)
	}
}

func TestKill(t *testing.T) {
	p, vols, _ := startHolder(t)
	pid := p.cmd.Process.Pid
	h := find(t, vols, pid)
	if h == nil {
		t.Fatal("没有找到占用进程")
	}
	if err := kill(uint32(pid), "1"); err == nil {
		t.Fatal("启动时间不符时应当拒绝")
	}
	if err := kill(uint32(pid), h.Created); err != nil {
		t.Fatal(err)
	}
	if find(t, vols, pid) != nil {
		t.Fatal("结束后仍显示占用")
	}
}

func TestUnder(t *testing.T) {
	for _, c := range []struct {
		path, root string
		want       bool
	}{
		{`\Device\HarddiskVolume1\a`, `\Device\HarddiskVolume1`, true},
		{`\Device\HarddiskVolume1`, `\Device\HarddiskVolume1`, true},
		{`\Device\HarddiskVolume10\a`, `\Device\HarddiskVolume1`, false},
		{`f:\a`, `F:\`, true},
		{`C:\a`, ``, false},
	} {
		if got := under(c.path, c.root); got != c.want {
			t.Errorf("under(%q, %q) = %v", c.path, c.root, got)
		}
	}
}

func TestParseBlockers(t *testing.T) {
	ev := `<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System/><EventData>` +
		`<Data Name='ProcessNameLength'>40</Data><Data Name='ProcessName'>\Device\HarddiskVolume3\Windows\notepad.exe</Data>` +
		`<Data Name='ProcessId'>42</Data></EventData></Event>`
	got := parseBlockers(ev + "\r\n" + ev)
	if len(got) != 1 || got[0] != "notepad.exe (PID 42)" {
		t.Fatalf("got %q", got)
	}
}
