//go:build linux

package gpu

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type linuxCollector struct {
	nv nvidiaProbe
}

// NewCollector returns a Linux multi-vendor GPU telemetry collector (NVIDIA -> AMD sysfs -> Intel sysfs).
func NewCollector() Collector {
	return &linuxCollector{}
}

func (c *linuxCollector) Collect() Stats {
	if st, ok := c.nv.collect(); ok {
		return st
	}
	if st, ok := readAMDSysfs(); ok {
		return st
	}
	if st, ok := readIntelSysfs(); ok {
		return st
	}
	return Stats{Available: false, Name: "N/A"}
}

func readAMDSysfs() (Stats, bool) {
	cards, _ := filepath.Glob("/sys/class/drm/card[0-9]*")
	for _, card := range cards {
		if strings.Contains(filepath.Base(card), "-") {
			continue
		}
		dev := filepath.Join(card, "device")
		vendor, err := readTrimmed(filepath.Join(dev, "vendor"))
		if err != nil || !strings.EqualFold(vendor, "0x1002") {
			continue
		}
		util, okUtil := readFloatFile(filepath.Join(dev, "gpu_busy_percent"))
		vramUsed, okUsed := readUintFile(filepath.Join(dev, "mem_info_vram_used"))
		vramTot, okTot := readUintFile(filepath.Join(dev, "mem_info_vram_total"))
		if !okUtil && !okTot {
			continue
		}
		temp, hasTemp, power, hasPow := readCardHwmon(dev)
		st := Stats{
			Available: true,
			Vendor:    "AMD",
			Name:      "AMD GPU",
			UtilPct:   clampFloat(util, 0, 100),
			TempC:     temp,
			HasTemp:   hasTemp,
			PowerW:    power,
			HasPower:  hasPow,
		}
		if okUsed && okTot && vramTot > 0 {
			st.VRAMUsed = vramUsed
			st.VRAMTotal = vramTot
			st.HasVRAM = true
		}
		return st, true
	}
	return Stats{}, false
}

func readIntelSysfs() (Stats, bool) {
	cards, _ := filepath.Glob("/sys/class/drm/card[0-9]*")
	for _, card := range cards {
		if strings.Contains(filepath.Base(card), "-") {
			continue
		}
		dev := filepath.Join(card, "device")
		vendor, err := readTrimmed(filepath.Join(dev, "vendor"))
		if err != nil || !strings.EqualFold(vendor, "0x8086") {
			continue
		}
		// Prefer actual hardware frequency (gt_act_freq_mhz) over sticky requested frequency (gt_cur_freq_mhz)
		cur, okCur := firstFloat(
			filepath.Join(card, "gt_act_freq_mhz"),
			filepath.Join(card, "gt/gt0/rps_act_freq_mhz"),
			filepath.Join(card, "gt_cur_freq_mhz"),
			filepath.Join(card, "gt/gt0/rps_cur_freq_mhz"),
		)
		maxF, okMax := firstFloat(
			filepath.Join(card, "gt_max_freq_mhz"),
			filepath.Join(card, "gt_RP0_freq_mhz"),
			filepath.Join(card, "gt/gt0/rps_max_freq_mhz"),
		)
		minF, _ := firstFloat(
			filepath.Join(card, "gt_min_freq_mhz"),
			filepath.Join(card, "gt_RPn_freq_mhz"),
			filepath.Join(card, "gt/gt0/rps_min_freq_mhz"),
		)
		if !okCur {
			continue
		}
		// Estimate utilization from dynamic frequency scaling ratio when hardware busy% isn't exposed
		var util float64
		if okMax && maxF > minF {
			util = clampFloat(100.0*(cur-minF)/(maxF-minF), 0, 100)
		} else if okMax && maxF > 0 {
			util = clampFloat(100.0*cur/maxF, 0, 100)
		}
		temp, hasTemp, power, hasPow := readCardHwmon(dev)
		return Stats{
			Available: true,
			Vendor:    "Intel",
			Name:      "Intel iGPU",
			UtilPct:   util,
			FreqMHz:   int(cur),
			TempC:     temp,
			HasTemp:   hasTemp,
			PowerW:    power,
			HasPower:  hasPow,
		}, true
	}
	return Stats{}, false
}

func readCardHwmon(dev string) (temp float64, hasTemp bool, power float64, hasPow bool) {
	hwmons, _ := filepath.Glob(filepath.Join(dev, "hwmon", "hwmon*"))
	for _, hw := range hwmons {
		if !hasTemp {
			if t, ok := readFloatFile(filepath.Join(hw, "temp1_input")); ok && t > 0 {
				temp = t / 1000.0
				hasTemp = true
			}
		}
		if !hasPow {
			if p, ok := readFloatFile(filepath.Join(hw, "power1_average")); ok && p > 0 {
				power = p / 1_000_000.0
				hasPow = true
			}
		}
	}
	return
}

func readTrimmed(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func readFloatFile(path string) (float64, bool) {
	s, err := readTrimmed(path)
	if err != nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func readUintFile(path string) (uint64, bool) {
	s, err := readTrimmed(path)
	if err != nil {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func firstFloat(paths ...string) (float64, bool) {
	for _, p := range paths {
		if v, ok := readFloatFile(p); ok {
			return v, true
		}
	}
	return 0, false
}
