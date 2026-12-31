package main

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNetPackets(t *testing.T) {
	a := []byte{0x45, 0, 0, 40, 0, 0, 0, 0, 64, 6, 0, 0, 1, 2, 3, 4, 10, 0, 0, 1, 1, 187, 4, 0}
	k, ok := netKey(a, false)
	if !ok || k.local.String() != "10.0.0.1:1024" || k.remote.String() != "1.2.3.4:443" {
		t.Fatal(k)
	}
	a[9] = 17
	k, _ = netKey(a, true)
	table := owners{netFlow{local: netip.MustParseAddrPort("0.0.0.0:443"), udp: true}: "app"}
	if table.lookup(k) != "app" {
		t.Fatal(k)
	}
	b := make([]byte, 60)
	b[0] = 0x60
	b[6] = 6
	b[23] = 1
	b[39] = 2
	b[41] = 80
	b[43] = 9
	k, ok = netKey(b, true)
	if !ok || k.local.String() != "[::1]:80" || k.remote.String() != "[::2]:9" {
		t.Fatal(k)
	}
	for i := 0; i < 44; i++ {
		if _, ok = netKey(b[:i], false); ok {
			t.Fatal(i)
		}
	}
}
func TestNetSchedule(t *testing.T) {
	for _, rate := range []int64{1, 64, 5120, 1048576} {
		lane := netLane{limit: rate}
		start := time.Now()
		for i := 0; i < 1000; i++ {
			now := start.Add(time.Duration(i) * time.Second / time.Duration(rate))
			at, ok := lane.reserve(now, 1024)
			if !ok || at.Sub(now) > time.Millisecond {
				t.Fatal(rate, i, at.Sub(now))
			}
		}
		if _, ok := lane.reserve(start.Add(-2*time.Second), 1024); ok {
			t.Fatal("queue unbounded")
		}
	}
}
func TestNetHistory(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	m := newMonitor(false, false)
	if err := m.setHistory(true); err != nil {
		t.Fatal(err)
	}
	m.last = time.Now().Add(-time.Second)
	m.delta["app"] = traffic{200, 300}
	m.tick(time.Now())
	m.save()
	again := newMonitor(false, false)
	if again.view("month").(map[string]any)["totals"].(netDay)["app"] != (traffic{200, 300}) {
		t.Fatal(again.book)
	}
	if again.enable(true) == nil {
		t.Fatal("needs admin")
	}
	d := newMonitor(true, false)
	d.enable(true)
	if d.set("Steam.exe", netRule{Down: 5120, Up: 64}) != nil {
		t.Fatal()
	}
	d.tick(time.Now())
	if d.rates["Steam.exe"] != (traffic{5120 * 1024, 64 * 1024}) {
		t.Fatal(d.rates)
	}
	d.set("Steam.exe", netRule{Block: true})
	d.tick(time.Now())
	if d.rates["Steam.exe"] != (traffic{}) {
		t.Fatal()
	}
	d.enable(false)
	if len(d.rules) != 0 {
		t.Fatal()
	}
}
func TestNetOwners(t *testing.T) {
	s, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	table, err := readOwners()
	if err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	if !strings.EqualFold(table.lookup(netFlow{local: netip.MustParseAddrPort(s.LocalAddr().String()), udp: true}), exe) {
		t.Fatal("UDP owner mismatch")
	}
	srv, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer srv.Close()
	conn, e := net.Dial("tcp4", srv.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	table, err = readOwners()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(table.lookup(netFlow{local: netip.MustParseAddrPort(conn.LocalAddr().String()), remote: netip.MustParseAddrPort(conn.RemoteAddr().String())}), exe) {
		t.Fatal("TCP owner mismatch")
	}
}

// Only run on request, with the test binary next to driver/. No external traffic.
func TestNetLoopbackDriver(t *testing.T) {
	if os.Getenv("DECK_NET_LOOPBACK") != "1" {
		t.Skip()
	}
	exe, _ := os.Executable()
	f, err := os.Create(filepath.Join(filepath.Dir(exe), "net-test.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	check := func(e error) {
		if e != nil {
			fmt.Fprintln(f, e)
			t.Fatal(e)
		}
	}
	recv, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	check(err)
	defer recv.Close()
	send, err := net.DialUDP("udp4", nil, recv.LocalAddr().(*net.UDPAddr))
	check(err)
	defer send.Close()
	id := strings.ToLower(exe)
	m := newMonitor(true, true)
	m.on = true
	m.rules[id] = netRule{Up: 64}
	filter := fmt.Sprintf("loopback and udp and udp.SrcPort == %d and udp.DstPort == %d", send.LocalAddr().(*net.UDPAddr).Port, recv.LocalAddr().(*net.UDPAddr).Port)
	m.mu.Lock()
	d, err := m.openFilter(true, filter)
	m.driver = d
	m.mu.Unlock()
	check(err)
	defer m.quit()
	buf := make([]byte, 1024)
	t0 := time.Now()
	for i := 0; i < 32; i++ {
		_, err = send.Write(buf)
		check(err)
	}
	recv.SetReadDeadline(time.Now().Add(4 * time.Second))
	for i := 0; i < 32; i++ {
		_, err = recv.Read(buf)
		check(err)
	}
	elapsed := time.Since(t0)
	fmt.Fprintln(f, "32 KiB at 64 KiB/s:", elapsed)
	if elapsed < 430*time.Millisecond || elapsed > 2*time.Second {
		check(fmt.Errorf("unexpected speed"))
	}
	m.mu.Lock()
	m.rules[id] = netRule{Block: true}
	m.mu.Unlock()
	recv.SetReadDeadline(time.Now().Add(350 * time.Millisecond))
	_, err = send.Write(buf)
	check(err)
	if _, err = recv.Read(buf); err == nil {
		check(fmt.Errorf("block failed"))
	}
	m.mu.Lock()
	delete(m.rules, id)
	m.mu.Unlock()
	recv.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, err = send.Write(buf)
	check(err)
	_, err = recv.Read(buf)
	check(err)
	fmt.Fprintln(f, "PASS: pacing, block, restore")
}
