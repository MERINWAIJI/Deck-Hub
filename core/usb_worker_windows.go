package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// usbDrives are the drives of this computer. One thing is done at a time,
// so that no query runs into an eject.
type usbDrives struct{ mu sync.Mutex }

func (u *usbDrives) List() []Drive {
	u.mu.Lock()
	defer u.mu.Unlock()
	return listDrives()
}

func (u *usbDrives) Fingerprint() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return fingerprint()
}

func (u *usbDrives) Scan(d Drive) (res ScanResult, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	err = callWorker(&res, "scan", d.ID)
	return
}

func (u *usbDrives) Release(d Drive, h Holder) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	return callWorker(nil, "release", d.ID, fmt.Sprint(h.PID), h.Created)
}

func (u *usbDrives) Close(h Holder) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	return closeGently(h.PID, h.Created)
}

func (u *usbDrives) Kill(h Holder) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	return kill(h.PID, h.Created)
}

func (u *usbDrives) Eject(d Drive) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	return eject(d.ID)
}

// letGo leaves the folder the app was started in, which would keep the
// drive that has it from being ejected.
func letGo() {
	if sys, err := windows.GetSystemDirectory(); err == nil {
		os.Chdir(sys)
	}
}

type workerReply struct {
	Error string          `json:"error,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

// workerFlag starts the app as a worker, which looks at the open files of
// all programs. Some queries never return: their threads go with it.
const workerFlag = "-worker"

func worker(args []string, out io.Writer) {
	data, err := runWorker(args)
	var reply workerReply
	if err != nil {
		reply.Error = err.Error()
	}
	reply.Data, _ = json.Marshal(data)
	json.NewEncoder(out).Encode(reply)
}

func runWorker(args []string) (any, error) {
	if len(args) < 2 {
		return nil, errors.New("参数不足")
	}
	d, err := findDrive(args[1])
	if err != nil {
		return nil, err
	}
	switch {
	case args[0] == "scan":
		return scan(d.Volumes)
	case args[0] == "release" && len(args) == 4:
		pid, err := strconv.ParseUint(args[2], 10, 32)
		if err != nil {
			return nil, err
		}
		return release(uint32(pid), args[3], d.Volumes)
	}
	return nil, errors.New("未知命令")
}

// callWorker has a worker run args and reads its answer into data.
func callWorker(data any, args ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, append([]string{workerFlag}, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return errors.New("扫描超时，请重试")
	}
	if err != nil {
		return fmt.Errorf("扫描进程异常退出：%w", err)
	}
	var r workerReply
	if err := json.Unmarshal(out, &r); err != nil {
		return err
	}
	if r.Error != "" {
		return errors.New(r.Error)
	}
	if data == nil {
		return nil
	}
	return json.Unmarshal(r.Data, data)
}
