package main

import (
	"net/netip"
	"os"
	"testing"
)

func TestProxyDirections(t *testing.T) {
	p := proxyInfo{ports: localProxies("http=127.0.0.1:7890;https=localhost:7891;socks=10.1.1.1:9000")}
	if len(p.ports) != 3 {
		t.Fatal(p.ports)
	}
	client := netip.MustParseAddrPort("127.0.0.1:51423")
	server := netip.MustParseAddrPort("127.0.0.1:7890")
	k := netFlow{local: client, remote: server}
	for i, f := range []netFlow{{local: server, remote: client}, k} {
		key, dir, ok := p.client(f)
		if !ok || dir != i || key != k {
			t.Fatal(key, dir, ok)
		}
	}
	k.remote = netip.MustParseAddrPort("127.0.0.1:64080")
	if _, _, ok := p.client(k); ok {
		t.Fatal("unrelated localhost")
	}
}
func TestProxyAccounting(t *testing.T) {
	day := netDay{viaLocal + "chrome": {800, 100}, viaTunnel + "chrome": {200, 50}, viaExit + "proxy": {1100, 170}, "direct": {50, 5}, "proxy": {40, 10}}
	exit, apps, local, relay := splitProxy(day)
	if len(exit) != 2 || exit["proxy"] != (traffic{1140, 180}) || apps["chrome"] != (traffic{1000, 150}) || local["chrome"][0] != 800 || relay["proxy"][0] != 1100 {
		t.Fatal(exit, apps, local, relay)
	}
	m := newMonitor(true, false)
	m.enable(true)
	if m.set("relay.exe", netRule{Block: true}) == nil {
		t.Fatal("proxy not protected")
	}
	if m.set(viaLocal+"Chrome.exe", netRule{Block: true}) == nil {
		t.Fatal("client counters used as targets")
	}
	if m.view("").(map[string]any)["rates"].(netDay)["relay.exe"][0] != 7340032 {
		t.Fatal("proxy missing")
	}
	m.quit()
}
func TestProxyLocalInfo(t *testing.T) {
	if os.Getenv("DECK_PROXY_INFO") != "1" {
		t.Skip()
	}
	o, e := readOwners()
	if e != nil {
		t.Fatal(e)
	}
	p := detectProxy(o)
	t.Log(p.label, p.filter, len(p.cores), p.cores)
	n := 0
	for k, id := range o {
		if _, dir, ok := p.client(k); ok && dir == 1 && id != "" {
			n++
		}
	}
	t.Log("identified local proxy connections", n)
}
