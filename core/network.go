package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type traffic [2]int64 // received, sent
type netRule struct {
	Down  int64 `json:"down"`
	Up    int64 `json:"up"`
	Block bool  `json:"block"`
}
type netDay map[string]traffic
type netBook map[string]netDay
type netMonitor struct {
	history, dirty          bool
	recent                  map[string]time.Time
	proxy                   proxyInfo
	loop                    *netDriver
	mu                      sync.Mutex
	demo, admin, on, closed bool
	book                    netBook
	rates, delta, session   netDay
	rules                   map[string]netRule
	driver                  *netDriver
	warning                 string
	last                    time.Time
	done                    chan struct{}
}

func netFile() string { return filepath.Join(filepath.Dir(configPath()), "traffic.json") }
func newMonitor(demo, admin bool) *netMonitor {
	m := &netMonitor{session: netDay{}, recent: map[string]time.Time{}, demo: demo, admin: admin, book: netBook{}, rates: netDay{}, delta: netDay{}, rules: map[string]netRule{}, done: make(chan struct{})}
	if !demo && loadConfig().NetworkHistory {
		if err := m.readHistory(); err != nil {
			m.warning = err.Error()
		} else {
			m.history = true
		}
	}
	return m
}
func (m *netMonitor) readHistory() error {
	if m.demo {
		return nil
	}
	data, err := os.ReadFile(netFile())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("读取历史流量失败：%w", err)
	}
	var book netBook
	if json.Unmarshal(data, &book) != nil || book == nil {
		return errors.New("历史记录读取失败，已保留原文件。实时监控不受影响。")
	}
	m.book = book
	return nil
}
func (m *netMonitor) setHistory(on bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errors.New("网络监控已关闭")
	}
	if on == m.history {
		return nil
	}
	// Account for the partial interval before changing persistence.
	if m.on && !m.demo && len(m.delta) > 0 {
		m.tick(time.Now())
	}
	if on {
		if err := m.readHistory(); err != nil {
			return err
		}
	} else {
		m.save()
		if m.dirty {
			return errors.New(m.warning)
		}
	}
	if !m.demo {
		if err := changeConfig(func(cfg *config) { cfg.NetworkHistory = on }); err != nil {
			if on {
				clear(m.book)
			}
			return err
		}
	}
	m.history = on
	if !on {
		clear(m.book)
	}

	return nil
}
func (m *netMonitor) start() {
	if !m.demo && m.admin && loadConfig().Network {
		if err := m.enable(true); err != nil {
			m.mu.Lock()
			m.warning = err.Error()
			m.mu.Unlock()
		}
	}
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		ticks := 0
		for {
			select {
			case <-m.done:
				return
			case now := <-t.C:
				if !m.demo && ticks%4 == 3 {
					m.mu.Lock()
					current := m.driver
					m.mu.Unlock()
					if current != nil {
						if table, e := readOwners(); e == nil {
							p := detectProxy(table)
							m.mu.Lock()
							if m.driver == current {
								m.refreshProxy(p)
							}
							m.mu.Unlock()
						}
					}
				}
				m.mu.Lock()
				if m.on {
					m.tick(now)
					ticks++
					if m.history && ticks%300 == 0 {
						m.save()
					}
				}
				m.mu.Unlock()
			}
		}
	}()
}
func addNet(day netDay, id string, v traffic) {
	a := day[id]
	day[id] = traffic{a[0] + v[0], a[1] + v[1]}
}
func (m *netMonitor) tick(now time.Time) {
	if m.demo {
		m.proxy.label = "示例隧道 · 127.0.0.1:7890"
		m.proxy.cores = map[string]string{"relay.exe": "示例隧道"}
		addNet(m.delta, viaExit+"relay.exe", traffic{7340032, 151000})
		addNet(m.delta, viaLocal+"Chrome.exe", traffic{4500000, 101000})
		addNet(m.delta, viaTunnel+"Cloud.exe", traffic{2410000, 32000})
		for i, id := range []string{"Steam.exe", "Edge.exe", "微信.exe"} {
			v := traffic{(29 + now.Unix()%9) * 1048576 >> (i * 5), 182000 >> i}
			r := m.rules[id]
			if r.Block {
				v = traffic{}
			}
			for k, limit := range []int64{r.Down, r.Up} {
				if limit > 0 {
					v[k] = min(v[k], limit*1024)
				}
			}
			addNet(m.delta, id, v)
		}
	}
	day := now.Format("2006-01-02")
	if m.history && len(m.delta) > 0 && m.book[day] == nil {
		m.book[day] = netDay{}
	}
	dt := max(0.01, now.Sub(m.last).Seconds())
	m.last = now
	m.rates = netDay{}
	for id, v := range m.delta {
		addNet(m.session, id, v)
		m.recent[id] = now
		if m.history {
			addNet(m.book[day], id, v)
			m.dirty = true
		}
		if !m.demo {
			for k := range v {
				v[k] = int64(float64(v[k]) / dt)
			}
		}
		m.rates[id] = v
	}
	for id, at := range m.recent {
		if now.Sub(at) >= 10*time.Second {
			delete(m.recent, id)
		} else if _, ok := m.rates[id]; !ok {
			m.rates[id] = traffic{}
		}
	}
	clear(m.delta)
}
func (m *netMonitor) save() {
	if !m.history || !m.dirty || m.closed {
		return
	}
	if m.demo {
		m.dirty = false
		return
	}
	for day := range m.book {
		if day < time.Now().AddDate(0, 0, -89).Format("2006-01-02") {
			delete(m.book, day)
		}
	}
	data, err := json.Marshal(m.book)
	file := netFile()
	if err == nil {
		err = os.MkdirAll(filepath.Dir(file), 0700)
	}
	if err == nil {
		err = os.WriteFile(file+".tmp", data, 0600)
	}
	if err == nil {
		err = os.Rename(file+".tmp", file)
	}
	if err != nil {
		m.warning = "流量记录保存失败：" + err.Error()
	} else {
		m.dirty = false
	}
}
func (m *netMonitor) stop() {
	if m.loop != nil {
		m.loop.close()
		m.loop = nil
	}
	if m.driver != nil {
		m.driver.close()
		m.driver = nil
	}
	if m.on {
		m.tick(time.Now())
		m.save()
	}
	m.proxy = proxyInfo{}
	m.on = false
	clear(m.recent)
	clear(m.rates)
	clear(m.rules)
}
func (m *netMonitor) quit() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stop()
	m.closed = true
	close(m.done)
}
func (m *netMonitor) enable(on bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errors.New("网络监控不可用")
	}
	if on == m.on {
		return nil
	}
	if !m.demo {
		if !m.admin {
			return errors.New("请以管理员身份重新启动")
		}
		if on {
			d, err := m.open(false)
			if err != nil {
				return err
			}
			m.driver = d
		}
		if loadConfig().Network != on {
			if err := changeConfig(func(c *config) { c.Network = on }); err != nil {
				if on {
					m.driver.close()
					m.driver = nil
				}
				return err
			}
		}
	}
	if !on {
		m.stop()
		return nil
	}
	if !m.demo {
		if table, e := readOwners(); e == nil {
			m.refreshProxy(detectProxy(table))
		}
	}
	m.last = time.Now()
	m.on = true
	m.warning = ""
	if m.demo {
		m.tick(m.last)
	}
	return nil
}
func (m *netMonitor) set(id string, r netRule) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.on || id == "" {
		return errors.New("请先开启网络监控并选择已识别的应用")
	}
	if strings.HasPrefix(id, "@") {
		return errors.New("代理明细仅供查看")
	}
	if r != (netRule{}) && m.proxy.cores[id] != "" {
		return errors.New("该进程正在为多个应用转发流量，已保护代理出口")
	}
	_, exists := m.rules[id]
	_, seen := m.book[time.Now().Format("2006-01-02")][id]
	_, recent := m.session[id]
	if !exists && !seen && !recent {
		return errors.New("本次运行尚未检测到此应用的网络活动")
	}
	if r.Up < 0 || r.Down < 0 || r.Up > 1048576 || r.Down > 1048576 {
		return errors.New("每个方向可设 0 至 1048576 KiB/s")
	}
	if !m.demo && (strings.HasPrefix(id, strings.ToLower(os.Getenv("SystemRoot"))+"\\") || filepath.Base(id) == "deck-core.exe" || filepath.Base(id) == "deck-hub.exe") {
		return errors.New("不能限制系统目录或 Deck Hub 的程序")
	}
	if r.Block {
		r = netRule{Block: true}
	}
	active := r != (netRule{})
	if !m.demo && ((active && len(m.rules) == 0) || (!active && exists && len(m.rules) == 1)) {
		d, err := m.open(active)
		if err != nil {
			return err
		}
		m.driver.close()
		m.driver = d
	}
	if active {
		m.rules[id] = r
	} else {
		delete(m.rules, id)
	}
	return nil
}
func (m *netMonitor) view(period string) any {
	m.mu.Lock()
	defer m.mu.Unlock()
	today := time.Now().Format("2006-01-02")
	if period == "" {
		period = today
	} else if period == "month" {
		period = today[:7]
	}
	totals := netDay{}
	current := period == "session" || !m.history
	if current {
		totals = m.session
	}
	dates := []string{}
	for date, day := range m.book {
		dates = append(dates, date)
		if !current && strings.HasPrefix(date, period) {
			for id, t := range day {
				addNet(totals, id, t)
			}
		}
	}
	rules := map[string]netRule{}
	rates := netDay{}
	for id, r := range m.rules {
		rules[id] = r
	}
	for id, t := range m.rates {
		rates[id] = t
	}
	rates, appRates, localRates, relayRates := splitProxy(rates)
	totals, appTotals, localTotals, relayTotals := splitProxy(totals)
	return map[string]any{"history": m.history, "proxy": m.proxy.label, "cores": m.proxy.cores, "appRates": appRates, "appTotals": appTotals, "localRates": localRates, "localTotals": localTotals, "relayRates": relayRates, "relayTotals": relayTotals, "on": m.on, "rates": rates, "rules": rules, "totals": totals, "dates": dates, "today": today, "warning": m.warning}
}
