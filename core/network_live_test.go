package main

import (
	"os"
	"testing"
	"time"
)

func TestLiveOnly(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	m := newMonitor(false, false)
	m.on = true
	start := time.Now()
	m.last = start
	for i := 1; i <= 620; i++ {
		m.delta["app"] = traffic{300, 100}
		m.tick(start.Add(time.Duration(i) * time.Second))
		m.save()
	}
	if len(m.book) != 0 || m.history || m.rates["app"] != (traffic{300, 100}) {
		t.Fatal("live counters")
	}
	if _, err := os.Stat(netFile()); !os.IsNotExist(err) {
		t.Fatal("history file created")
	}
	m.tick(start.Add(631 * time.Second))
	if len(m.rates) != 0 {
		t.Fatal("stale apps")
	}
	m.quit()
	if _, err := os.Stat(netFile()); !os.IsNotExist(err) {
		t.Fatal("history written at exit")
	}
}
func TestDisableHistory(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	m := newMonitor(false, false)
	m.on = true
	if e := m.setHistory(true); e != nil {
		t.Fatal(e)
	}
	m.delta["app"] = traffic{900, 800}
	m.tick(time.Now())
	if e := m.setHistory(false); e != nil {
		t.Fatal(e)
	}
	info, e := os.Stat(netFile())
	if e != nil {
		t.Fatal(e)
	}
	m.delta["app"] = traffic{700, 600}
	m.tick(time.Now())
	m.save()
	m.quit()
	after, e := os.Stat(netFile())
	if e != nil || after.ModTime() != info.ModTime() {
		t.Fatal("file changed")
	}
	n := newMonitor(false, false)
	if n.history || len(n.book) > 0 {
		t.Fatal("history loaded while disabled")
	}
	if e := n.setHistory(true); e != nil {
		t.Fatal(e)
	}
	if n.view("month").(map[string]any)["totals"].(netDay)["app"] != (traffic{900, 800}) {
		t.Fatal("history mismatch")
	}
}

func TestSessionUsage(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	m := newMonitor(false, false)
	m.on = true
	now := time.Now()
	m.last = now.Add(-time.Second)
	m.delta["app"] = traffic{1000, 200}
	m.delta[viaExit+"relay"] = traffic{502, 80}
	m.delta[viaLocal+"browser"] = traffic{450, 60}
	m.tick(now)
	m.tick(now.Add(12 * time.Second))
	usage := func(k string) netDay { return m.view("session").(map[string]any)[k].(netDay) }
	if len(m.rates) != 0 || usage("totals")["app"] != (traffic{1000, 200}) || len(usage("totals")) != 2 || usage("appTotals")["browser"][0] != 450 {
		t.Fatal("idle or proxy accounting")
	}
	m.stop()
	if usage("totals")["app"][0] != 1000 {
		t.Fatal("pause reset totals")
	}
	if _, e := os.Stat(netFile()); !os.IsNotExist(e) {
		t.Fatal("session touched disk")
	}
	m.on = true
	m.delta["app"] = traffic{100, 20}
	if e := m.setHistory(true); e != nil {
		t.Fatal(e)
	}
	m.delta["app"] = traffic{90, 10}
	if e := m.setHistory(false); e != nil {
		t.Fatal(e)
	}
	if usage("totals")["app"] != (traffic{1190, 230}) {
		t.Fatal("history switch reset totals")
	}
	m.quit()
	fresh := newMonitor(false, false)
	if e := fresh.setHistory(true); e != nil {
		t.Fatal(e)
	}
	if len(fresh.view("session").(map[string]any)["totals"].(netDay)) != 0 || fresh.view("").(map[string]any)["totals"].(netDay)["app"] != (traffic{90, 10}) {
		t.Fatal("history mixed with session")
	}
}
