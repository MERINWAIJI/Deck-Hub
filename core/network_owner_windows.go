package main

import (
	"encoding/binary"
	"golang.org/x/sys/windows"
	"net/netip"
	"strings"
	"time"
	"unsafe"
)

type netFlow struct {
	local, remote netip.AddrPort
	udp           bool
}
type owners map[netFlow]string

var ipHelp = windows.NewLazySystemDLL("iphlpapi.dll")
var tables = []*windows.LazyProc{ipHelp.NewProc("GetExtendedTcpTable"), ipHelp.NewProc("GetExtendedUdpTable")}
var leNet = binary.LittleEndian
var beNet = binary.BigEndian

func hostPort(b []byte, n int) netip.AddrPort {
	a, _ := netip.AddrFromSlice(b[:n])
	off := n
	if n == 16 {
		off += 4
	}
	return netip.AddrPortFrom(a.Unmap(), beNet.Uint16(b[off:]))
}
func readOwners() (owners, error) {
	o := owners{}
	paths := map[uint32]string{}
	var fallback map[uint32]string
	for _, family := range []uintptr{windows.AF_INET, windows.AF_INET6} {
		for proto, p := range tables {
			udp := proto == 1
			// MIB_TCPROW_OWNER_PID / MIB_TCP6ROW_OWNER_PID and UDP counterparts.
			class, size, n, off, pid := uintptr(5), 24, 4, 4, 20
			if family == windows.AF_INET6 {
				size, n, off, pid = 56, 16, 0, 52
			}
			if udp {
				class, off = 1, 0
				if n == 4 {
					size, pid = 12, 8
				} else {
					size, pid = 28, 24
				}
			}
			var b []byte
			length := uint32(16384)
			for {
				b = make([]byte, length)
				rc, _, _ := p.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&length)), 0, family, class, 0)
				if rc == 0 {
					break
				}
				if rc != 122 {
					return nil, windows.Errno(rc)
				}
				length += 4096
			}
			count := int(leNet.Uint32(b))
			b = b[4:]
			for ; count > 0 && len(b) >= size; count, b = count-1, b[size:] {
				k := netFlow{local: hostPort(b[off:], n), udp: udp}
				if !udp {
					k.remote = hostPort(b[off+8:], 4)
					if n == 16 {
						k.remote = hostPort(b[24:], 16)
					}
					if k.remote.Port() == 0 {
						k.remote = netip.AddrPort{}
					}
				}
				owner := leNet.Uint32(b[pid:])
				path, ok := paths[owner]
				if !ok {
					if h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, owner); e == nil {
						var buf [1024]uint16
						length := uint32(len(buf))
						if windows.QueryFullProcessImageName(h, 0, &buf[0], &length) == nil {
							path = strings.ToLower(windows.UTF16ToString(buf[:length]))
						}
						windows.CloseHandle(h)
					}
					if path == "" && owner > 4 {
						if fallback == nil {
							fallback = protectedNames()
						}
						path = fallback[owner]
					}
					paths[owner] = path
				}
				if prev, found := o[k]; found && prev != path {
					path = ""
				}
				o[k] = path
			}
		}
	}
	return o, nil
}
func (o owners) lookup(k netFlow) string {
	if id, ok := o[k]; ok || !k.udp {
		return id
	}
	a := netip.IPv4Unspecified()
	if k.local.Addr().Is6() {
		a = netip.IPv6Unspecified()
	}
	k.local = netip.AddrPortFrom(a, k.local.Port())
	return o[k]
}
func netKey(b []byte, out bool) (netFlow, bool) {
	var k netFlow
	if len(b) < 20 {
		return k, false
	}
	var src, dst netip.Addr
	var proto byte
	var i int
	switch b[0] >> 4 {
	case 4:
		i = int(b[0]&15) * 4
		if i < 20 || beNet.Uint16(b[6:])&8191 != 0 {
			return k, false
		}
		proto = b[9]
		src, _ = netip.AddrFromSlice(b[12:16])
		dst, _ = netip.AddrFromSlice(b[16:20])
	case 6:
		if len(b) < 40 {
			return k, false
		}
		i = 40
		proto = b[6]
		src, _ = netip.AddrFromSlice(b[8:24])
		dst, _ = netip.AddrFromSlice(b[24:40])
		for proto == 0 || proto == 43 || proto == 60 || proto == 44 {
			if i+8 > len(b) {
				return k, false
			}
			step := (int(b[i+1]) + 1) * 8
			if proto == 44 {
				if beNet.Uint16(b[i+2:])&0xfff8 != 0 {
					return k, false
				}
				step = 8
			}
			proto = b[i]
			i += step
		}
	default:
		return k, false
	}
	if i+4 > len(b) || (proto != 6 && proto != 17) {
		return k, false
	}
	k.udp = proto == 17
	k.local = netip.AddrPortFrom(src.Unmap(), beNet.Uint16(b[i:]))
	k.remote = netip.AddrPortFrom(dst.Unmap(), beNet.Uint16(b[i+2:]))
	if !out {
		k.local, k.remote = k.remote, k.local
	}
	if k.udp {
		k.remote = netip.AddrPort{}
	}
	return k, true
}

type netIndex struct {
	data owners
	next time.Time
}

func (idx *netIndex) find(key netFlow, active bool) (string, error) {
	now := time.Now()
	id := idx.data.lookup(key)
	if now.After(idx.next) || (active && id == "" && now.After(idx.next.Add(-950*time.Millisecond))) {
		if data, err := readOwners(); err == nil {
			idx.data = data
		} else {
			return "", err
		}
		idx.next = now.Add(time.Second)
		id = idx.data.lookup(key)
	}
	return id, nil
}
