package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unsafe"
)

type netAddress [10]uint64
type netDriver struct {
	handle                        uintptr
	recv, send, shutdown, release *windows.LazyProc
	active                        bool
	done                          chan struct{}
	guard                         sync.RWMutex
	idx                           netIndex
}

func (m *netMonitor) open(active bool) (*netDriver, error) {
	return m.openFilter(active, "!loopback and (tcp or udp)")
}
func (m *netMonitor) openFilter(active bool, expression string) (*netDriver, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	folder := filepath.Join(filepath.Dir(exe), "driver")
	for name, hash := range map[string]string{
		"WinDivert.dll":   "c1e060ee19444a259b2162f8af0f3fe8c4428a1c6f694dce20de194ac8d7d9a2",
		"WinDivert64.sys": "8da085332782708d8767bcace5327a6ec7283c17cfb85e40b03cd2323a90ddc2",
	} {
		b, e := os.ReadFile(filepath.Join(folder, name))
		if e != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != hash {
			return nil, errors.New("网络组件缺失或校验失败，请重新安装 Deck Hub")
		}
	}
	o, err := readOwners()
	if err != nil {
		return nil, fmt.Errorf("读取网络连接失败：%w", err)
	}
	dll := windows.NewLazyDLL(filepath.Join(folder, "WinDivert.dll"))
	open := dll.NewProc("WinDivertOpen")
	d := &netDriver{active: active, done: make(chan struct{}), recv: dll.NewProc("WinDivertRecv"), send: dll.NewProc("WinDivertSend"), shutdown: dll.NewProc("WinDivertShutdown"), release: dll.NewProc("WinDivertClose"), idx: netIndex{o, time.Now().Add(time.Second)}}
	for _, proc := range []*windows.LazyProc{open, d.recv, d.send, d.shutdown, d.release} {
		if e := proc.Find(); e != nil {
			return nil, e
		}
	}
	filter, _ := windows.BytePtrFromString(expression)
	flags, priority := uintptr(5), uintptr(0)
	if active {
		flags, priority = 0, 10
	}
	h, _, e := open.Call(uintptr(unsafe.Pointer(filter)), 0, priority, flags)
	if h == ^uintptr(0) {
		return nil, fmt.Errorf("无法启动 WinDivert，请检查管理员权限及驱动兼容性：%w", e)
	}
	d.handle = h
	go d.run(m)
	return d, nil
}
func (d *netDriver) close() {
	close(d.done)
	d.shutdown.Call(d.handle, 3)
	// Recv may be waiting in the kernel. Release after the receive loop exits.
}
func (d *netDriver) transmit(b []byte, a *netAddress) bool {
	d.guard.RLock()
	defer d.guard.RUnlock()
	select {
	case <-d.done:
		return true
	default:
	}
	ok, _, _ := d.send.Call(d.handle, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 0, uintptr(unsafe.Pointer(a)))
	return ok != 0
}

type netPacket struct {
	b  []byte
	a  netAddress
	at time.Time
}
type netLane struct {
	next    time.Time
	packets chan netPacket
	limit   int64
}
type laneKey struct {
	id  string
	dir int
}

func (l *netLane) reserve(now time.Time, n int) (time.Time, bool) {
	if l.next.Before(now) {
		l.next = now
	}
	if l.next.Sub(now) > time.Second {
		return time.Time{}, false
	}
	at := l.next
	l.next = l.next.Add(time.Duration(n) * time.Second / time.Duration(1024*l.limit))
	return at, true
}
func (d *netDriver) deliver(m *netMonitor, k laneKey, l *netLane) {
	for {
		select {
		case <-d.done:
			return
		case p, ok := <-l.packets:
			if !ok {
				return
			}
			if wait := time.Until(p.at); wait > 0 {
				select {
				case <-d.done:
					return
				case <-time.After(wait):
				}
			}
			m.mu.Lock()
			r := m.rules[k.id]
			valid := m.driver == d && !r.Block
			m.mu.Unlock()
			if valid {
				if !d.transmit(p.b, &p.a) {
					d.failed(m)
					return
				}
				m.count(k, len(p.b))
			}
		}
	}
}
func (m *netMonitor) count(k laneKey, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.on {
		v := m.delta[k.id]
		v[k.dir] += int64(n)
		m.delta[k.id] = v
	}
}
func (d *netDriver) failed(m *netMonitor) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loop == d {
		d.close()
		m.loop = nil
		m.proxy.label += " · 本机来源读取中断"
		return
	}
	if m.driver == d {
		m.stop()
		m.warning = "网络组件中断，已解除全部规则。请重新开启记录。"
	}
}
func (d *netDriver) run(m *netMonitor) {
	defer func() { d.guard.Lock(); d.release.Call(d.handle); d.guard.Unlock() }()
	lanes := map[laneKey]*netLane{}
	b := make([]byte, 65575)
	for {
		var n uint32
		var a netAddress
		ok, _, _ := d.recv.Call(d.handle, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&a)))
		select {
		case <-d.done:
			return
		default:
		}
		if ok == 0 || n == 0 {
			d.failed(m)
			return
		}
		out := a[1]&(1<<17) != 0
		key, known := netKey(b[:n], out)
		var k laneKey
		if !d.active && a[1]&(1<<18) != 0 {
			m.mu.Lock()
			p := m.proxy
			valid := m.loop == d
			m.mu.Unlock()
			if !valid {
				return
			}
			client, dir, match := p.client(key)
			if !known || !match {
				continue
			}
			id, err := d.idx.find(client, true)
			if err != nil {
				d.failed(m)
				return
			}
			if p.cores[id] == "" {
				m.count(laneKey{id: viaLocal + id, dir: dir}, int(n))
			}
			continue
		}
		if out {
			k.dir = 1
		}
		if known {
			var err error
			k.id, err = d.idx.find(key, d.active)
			if err != nil {
				if d.active {
					d.transmit(b[:n], &a)
				}
				d.failed(m)
				return
			}
		}
		m.mu.Lock()
		r := m.rules[k.id]
		_, tun := m.proxy.tunnels[uint32(a[2])]
		relay := m.proxy.cores[k.id] != ""
		if relay || tun {
			r = netRule{}
		}
		current := m.driver == d
		m.mu.Unlock()
		if !current {
			return
		}
		if d.active {
			if r.Block {
				continue
			}
			limit := [2]int64{r.Down, r.Up}[k.dir]
			if limit > 0 {
				l := lanes[k]
				if l == nil || l.limit != limit {
					if l != nil {
						close(l.packets)
					}
					l = &netLane{limit: limit, packets: make(chan netPacket, 512)}
					lanes[k] = l
					go d.deliver(m, k, l)
				}
				if len(l.packets) < cap(l.packets) {
					if at, ok := l.reserve(time.Now(), int(n)); ok {
						l.packets <- netPacket{append([]byte(nil), b[:n]...), a, at}
					}
				}
				continue
			}
			if !d.transmit(b[:n], &a) {
				d.failed(m)
				return
			}
		}
		if tun {
			if relay {
				continue
			}
			k.id = viaTunnel + k.id
		} else if relay {
			k.id = viaExit + k.id
		}
		m.count(k, int(n))
	}
}
