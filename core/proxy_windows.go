package main

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The client side of a proxy transfer is an attribution, not extra WAN bytes.
// Prefixes cannot collide with the absolute Windows paths in the old log.
const viaLocal = "@local:"
const viaTunnel = "@tun:"
const viaExit = "@exit:"

type proxyInfo struct {
	ports   map[netip.AddrPort]bool
	tunnels map[uint32]string
	cores   map[string]string
	filter  string
	label   string
}

func localProxies(s string) map[netip.AddrPort]bool {
	ports := map[netip.AddrPort]bool{}
	for _, entry := range strings.Split(strings.ToLower(s), ";") {
		entry = strings.TrimSpace(entry)
		if _, v, ok := strings.Cut(entry, "="); ok {
			entry = v
		}
		if _, v, ok := strings.Cut(entry, "://"); ok {
			entry = v
		}
		if strings.HasPrefix(entry, "localhost:") {
			ports6, e := netip.ParseAddrPort("[::1]:" + strings.TrimPrefix(entry, "localhost:"))
			if e == nil && ports6.Port() != 0 {
				ports[ports6] = true
			}
			entry = "127.0.0.1:" + strings.TrimPrefix(entry, "localhost:")
		}
		if a, e := netip.ParseAddrPort(entry); e == nil && a.Addr().IsLoopback() && a.Port() != 0 {
			ports[a] = true
		}
	}
	return ports
}

func systemProxies() map[netip.AddrPort]bool {
	k, e := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if e != nil {
		return nil
	}
	defer k.Close()
	enabled, _, _ := k.GetIntegerValue("ProxyEnable")
	if enabled != 1 {
		return nil
	}
	s, _, _ := k.GetStringValue("ProxyServer")
	return localProxies(s)
}

func tunnelAdapters() map[uint32]string {
	size := uint32(16384)
	for size < 4<<20 {
		b := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&b[0]))
		e := windows.GetAdaptersAddresses(windows.AF_UNSPEC, 0, 0, first, &size)
		if e == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if e != nil {
			break
		}
		result := map[uint32]string{}
		for a := first; a != nil; a = a.Next {
			if a.OperStatus != 1 || a.IfType != 53 {
				continue
			}
			desc := strings.ToLower(windows.UTF16PtrToString(a.Description))
			if strings.Contains(desc, "tunnel") || strings.Contains(desc, "wintun") {
				result[a.IfIndex] = windows.UTF16PtrToString(a.FriendlyName)
			}
		}
		return result
	}
	return nil
}

func detectProxy(o owners) proxyInfo {
	p := proxyInfo{ports: systemProxies(), tunnels: tunnelAdapters(), cores: map[string]string{}}
	labels := []string{}
	filters := []string{}
	for a := range p.ports {
		labels = append(labels, a.String())
		filters = append(filters, fmt.Sprintf("(tcp.SrcPort == %d or tcp.DstPort == %d)", a.Port(), a.Port()))
		for k, id := range o {
			if k.udp || k.remote.IsValid() || id == "" || k.local.Port() != a.Port() {
				continue
			}
			if k.local == a || k.local.Addr().IsUnspecified() {
				p.cores[id] = "系统代理"
			}
		}
	}
	for index, name := range p.tunnels {
		labels = append(labels, name)
		iface, err := net.InterfaceByIndex(int(index))
		if err != nil {
			continue
		}
		ips, _ := iface.Addrs()
		for _, ip := range ips {
			prefix, e := netip.ParsePrefix(ip.String())
			if e != nil {
				continue
			}
			for k, id := range o {
				if id != "" && !k.udp && !k.remote.IsValid() && k.local.Addr() == prefix.Addr() && (p.cores[id] != "" || k.local.Port() >= 49152) {
					p.cores[id] = name
				}
			}
		}
	}
	slices.Sort(labels)
	slices.Sort(filters)
	p.label = strings.Join(labels, " · ")
	if len(filters) > 0 {
		p.filter = "loopback and tcp and (" + strings.Join(filters, " or ") + ")"
	}
	return p
}

// WinDivert reports both directions of a loopback TCP pair as outbound.
func (p proxyInfo) client(k netFlow) (netFlow, int, bool) {
	if k.udp || !k.local.Addr().IsLoopback() || !k.remote.Addr().IsLoopback() {
		return k, 0, false
	}
	src, dst := p.ports[k.local], p.ports[k.remote]
	if src == dst {
		return k, 0, false
	}
	if src {
		k.local, k.remote = k.remote, k.local
		return k, 0, true
	}
	return k, 1, true
}

func (m *netMonitor) refreshProxy(p proxyInfo) {
	if m.loop != nil && p.filter != m.proxy.filter {
		m.loop.close()
		m.loop = nil
	}
	m.proxy = p
	if p.filter != "" && m.loop == nil {
		d, err := m.openFilter(false, p.filter)
		if err != nil {
			m.proxy.label += " · 本机来源读取失败"
			return
		}
		m.loop = d
	}
}

func splitProxy(day netDay) (netDay, netDay, netDay, netDay) {
	exit, apps, local, relay := netDay{}, netDay{}, netDay{}, netDay{}
	for key, t := range day {
		switch {
		case strings.HasPrefix(key, viaLocal):
			id := strings.TrimPrefix(key, viaLocal)
			addNet(apps, id, t)
			addNet(local, id, t)
		case strings.HasPrefix(key, viaTunnel):
			addNet(apps, strings.TrimPrefix(key, viaTunnel), t)
		case strings.HasPrefix(key, viaExit):
			id := strings.TrimPrefix(key, viaExit)
			addNet(exit, id, t)
			addNet(relay, id, t)
		default:
			addNet(exit, key, t)
		}
	}
	return exit, apps, local, relay
}

// Protected services can expose a process image name without granting path access.
// Name-only identities are display-only and never valid rule targets.
func protectedNames() map[uint32]string {
	result := map[uint32]string{}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return result
	}
	defer windows.CloseHandle(snap)
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	for e := windows.Process32First(snap, &p); e == nil; e = windows.Process32Next(snap, &p) {
		if p.ProcessID > 4 {
			result[p.ProcessID] = "@image:" + strings.ToLower(windows.UTF16ToString(p.ExeFile[:]))
		}
	}
	return result
}
