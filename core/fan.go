package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Fan is one fan as alienfan-cli reports it.
type Fan struct {
	ID      int    `json:"id"`
	Kind    string `json:"kind"` // "CPU", "GPU" or ""
	RPM     int    `json:"rpm"`
	Percent int    `json:"percent"`
	Boost   int    `json:"boost"`
}

// Temp is one temperature sensor.
type Temp struct {
	Name  string `json:"name"`
	Value int    `json:"value"`
}

// Power is what the processor and the graphics card draw, in watts; nil when
// it cannot be read.
type Power struct {
	CPU       *float64 `json:"cpu"`
	GPU       *float64 `json:"gpu"`
	GPULimit  float64  `json:"gpuLimit"` // 0 when unknown
	GPUAsleep bool     `json:"gpuAsleep"`

	// The frequency in MHz, 0 when unknown.
	CPUMHz   int `json:"cpuMHz"`   // of the fastest performance core
	SmallMHz int `json:"smallMHz"` // of the fastest efficiency core, if there are any
	GPUMHz   int `json:"gpuMHz"`
	GPUTop   int `json:"gpuTop"` // the highest that the card can do

	// Memory in use, in MB. The totals are 0 when unknown.
	RAM       int `json:"ram"`
	RAMTotal  int `json:"ramTotal"`
	VRAM      int `json:"vram"`
	VRAMTotal int `json:"vramTotal"`
}

// Snapshot is one reading of the fan hardware.
type Snapshot struct {
	Supported bool
	Fans      []Fan
	Temps     []Temp
	Dell      []Temp // what the BIOS of a Dell adds: these have names
	Powers    int    // number of power modes the BIOS offers
	Power     int    // raw BIOS code of the current mode, -1 when unknown
	GMode     bool
	HasGMode  bool
	HasTCC    bool
	TCC       int
	MaxTCC    int
	Watts     Power
}

// pollArgs are read-only commands: a poll never changes the hardware.
var pollArgs = []string{"rpm", "percent", "getfans", "temp", "getpower", "gmode", "gettcc"}

var (
	reBanner = regexp.MustCompile(`^Supported hardware \(-?\d+\) detected, (\d+) fans, (\d+) sensors, (\d+) power states(.*)\.$`)
	reFan    = regexp.MustCompile(`^Fan( CPU| GPU)? (\d+) (RPM|Percent|boost): (-?\d+)$`)
	rePower  = regexp.MustCompile(`^Power mode: .*\(([0-9a-f]+)\)$`)
	reSet    = regexp.MustCompile(`Power mode set to .*\(([0-9a-f]+)\)`)
	reTCC    = regexp.MustCompile(`^Current TCC is (-?\d+) \(max (-?\d+)\)$`)
	reTemp   = regexp.MustCompile(`^(.+): (-?\d+)$`)
)

// parseSnapshot reads what alienfan-cli prints for pollArgs.
func parseSnapshot(out string) (Snapshot, error) {
	sn := Snapshot{Power: -1}
	fan := func(id int, kind string) *Fan {
		for i := range sn.Fans {
			if sn.Fans[i].ID == id {
				return &sn.Fans[i]
			}
		}
		sn.Fans = append(sn.Fans, Fan{ID: id, Kind: strings.TrimSpace(kind)})
		return &sn.Fans[len(sn.Fans)-1]
	}
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		if m := reBanner.FindStringSubmatch(line); m != nil {
			sn.Supported = true
			sn.Powers = atoi(m[3])
			sn.HasGMode = strings.Contains(m[4], "G-Mode")
			sn.HasTCC = strings.Contains(m[4], "TCC")
		} else if m := reFan.FindStringSubmatch(line); m != nil {
			f, v := fan(atoi(m[2]), m[1]), atoi(m[4])
			switch m[3] {
			case "RPM":
				f.RPM = v
			case "Percent":
				f.Percent = v
			case "boost":
				f.Boost = v
			}
		} else if m := rePower.FindStringSubmatch(line); m != nil {
			sn.Power = hex(m[1])
		} else if strings.HasPrefix(line, "G-mode is ") {
			sn.GMode = strings.HasSuffix(line, "On")
		} else if m := reTCC.FindStringSubmatch(line); m != nil {
			sn.TCC, sn.MaxTCC = atoi(m[1]), atoi(m[2])
		} else if m := reTemp.FindStringSubmatch(line); m != nil {
			sn.Temps = append(sn.Temps, Temp{m[1], atoi(m[2])})
		}
	}
	if !sn.Supported {
		return sn, fmt.Errorf("alienfan-cli 没有识别到受支持的硬件")
	}
	return sn, nil
}

// dellKinds are the kinds of sensor in a Dell, as Linux's dell-wmi-ddv driver
// has them.
var dellKinds = map[byte]string{
	0x00: "CPU", 0x11: "显卡", 0x22: "内存", 0x33: "其他", 0x44: "机内环境", 0x52: "内存条", 0x55: "硬盘",
	0x62: "内存条 2", 0x73: "芯片组", 0x83: "充电电路", 0xbb: "内存 3",
}

// g16Names are for the sensors of a G16 7630, which has these kinds in this
// order. Its BIOS gives the same ones, in the same order, to Intel's thermal
// framework, and says there what they are.
var (
	g16Kinds = "\x00\x91\xff\x11\x52\x62\x83"
	g16Names = []string{"CPU", "显存", "电池", "显卡", "CPU 供电", "显卡供电", "机内环境"}
)

// parseDell reads the answer of a Dell's BIOS: for each sensor its kind, the
// temperature now, the lowest, the highest and a byte of unknown use, and
// after the last one 0xff. The CPU and the GPU are left out: alienfan-cli has
// them.
func parseDell(raw []byte) ([]Temp, error) {
	const size = 5
	if len(raw)%size != 1 || raw[len(raw)-1] != 0xff {
		return nil, fmt.Errorf("看不懂戴尔接口的回答：% x", raw)
	}
	var kinds []byte
	for i := 0; i+size < len(raw); i += size {
		kinds = append(kinds, raw[i])
	}
	var ts []Temp
	for i, kind := range kinds {
		name, ok := dellKinds[kind]
		if string(kinds) == g16Kinds {
			name = g16Names[i]
		} else if !ok {
			name = "未知传感器"
		}
		if kind != 0x00 && kind != 0x11 {
			ts = append(ts, Temp{name, int(int8(raw[i*size+1]))})
		}
	}
	return ts, nil
}

const boardSensor = "主板传感器"

// sensors lists the temperatures for the window: of the CPU and the GPU, and
// the rest. A sensor without a reading says 0 or less and is left out.
func (sn Snapshot) sensors() (first, rest []Temp) {
	add := func(name string, t Temp) { rest = append(rest, Temp{name, t.Value}) }
	for _, t := range sn.Temps {
		switch kind, _, _ := strings.Cut(t.Name, " sensor "); {
		case t.Value <= 0, kind == "ESIF" && len(sn.Dell) > 0: // those of sn.Dell, without names
		case t.Name == "CPU Internal Thermistor":
			first = append(first, Temp{"CPU（处理器）", t.Value})
		case t.Name == "GPU Internal Thermistor":
			first = append(first, Temp{"GPU（显卡）", t.Value})
		case t.Name == "Motherboard Thermistor":
			add("主板", t)
		case kind == "ESIF": // from Intel's thermal framework, which does not say where they are
			add(boardSensor, t)
		case kind == "SSD":
			add("硬盘", t)
		default:
			add(t.Name, t)
		}
	}
	for _, t := range sn.Dell {
		if t.Value > 0 {
			add(t.Name, t)
		}
	}
	// Those of the same name get a number.
	total, n := map[string]int{}, map[string]int{}
	for _, t := range rest {
		total[t.Name]++
	}
	for i, t := range rest {
		if total[t.Name] > 1 {
			n[t.Name]++
			rest[i].Name = fmt.Sprint(t.Name, " ", n[t.Name])
		}
	}
	return first, rest
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

func hex(s string) int { n, _ := strconv.ParseInt(s, 16, 32); return int(n) }

// Raw BIOS codes of the power modes.
const (
	modeManual   = 0x00
	modeBalanced = 0xa0
	modeGMode    = 0xab
)

var modeNames = map[int]string{
	modeManual: "手动", modeBalanced: "均衡", 0xa1: "均衡性能", 0xa2: "凉爽",
	0xa3: "安静", 0xa4: "性能", 0xa5: "低功耗", modeGMode: "G 模式",
}

func modeName(code int) string {
	if n, ok := modeNames[code]; ok {
		return n
	}
	if code < 0 {
		return "未知"
	}
	return fmt.Sprintf("模式 %X", code)
}

// setPower switches to the mode with the raw code. alienfan-cli takes an
// index and only says afterwards which mode that was, so order is a guess
// that is corrected from its answers.
func setPower(run func(args ...string) (string, error), order []int, code int) error {
	for range order {
		idx := indexOf(order, code)
		if idx < 0 {
			break
		}
		out, err := run("setpower=" + strconv.Itoa(idx))
		if err != nil {
			return err
		}
		m := reSet.FindStringSubmatch(out)
		if m == nil {
			return fmt.Errorf("切换失败：%s", lastLine(out))
		}
		got := hex(m[1])
		if got == code {
			return nil
		}
		if j := indexOf(order, got); j >= 0 && j != idx {
			order[idx], order[j] = order[j], order[idx]
		} else {
			break
		}
	}
	return fmt.Errorf("硬件没有接受“%s”", modeName(code))
}

func indexOf(xs []int, x int) int {
	for i, v := range xs {
		if v == x {
			return i
		}
	}
	return -1
}

func lastLine(out string) string {
	ls := strings.Split(strings.TrimSpace(out), "\n")
	return strings.TrimSpace(ls[len(ls)-1])
}
