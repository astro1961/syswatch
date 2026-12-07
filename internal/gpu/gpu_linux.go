//go:build linux

package gpu

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

type intelProbe struct {
	mu sync.Mutex

	// Tier 1: Intel i915 PMU rcs0-busy via perf_event_open (exact btop / intel_gpu_top parity when cap_perfmon is available)
	pmuTried  bool
	pmuFD     int
	prevPMUNs uint64
	prevPMUAt time.Time
	hasPrevPM bool

	// Tier 2: Unprivileged hardware RC6 sleep residency counter (/sys/class/drm/card*/power/rc6_residency_ms)
	prevRC6Ms uint64
	prevRC6At time.Time
	hasPrevRC bool
}

type linuxCollector struct {
	nv    nvidiaProbe
	intel intelProbe
}

// NewCollector returns a Linux multi-vendor GPU telemetry collector (NVIDIA -> AMD sysfs -> Intel PMU/RC6/sysfs).
func NewCollector() Collector {
	return &linuxCollector{
		intel: intelProbe{pmuFD: -1},
	}
}

func (c *linuxCollector) Collect() Stats {
	if st, ok := c.nv.collect(); ok {
		return st
	}
	if st, ok := readAMDSysfs(); ok {
		return st
	}
	if st, ok := c.intel.collect(); ok {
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

func (p *intelProbe) initPMULocked() {
	if p.pmuTried {
		return
	}
	p.pmuTried = true
	p.pmuFD = -1

	typeStr, err := readTrimmed("/sys/devices/i915/type")
	if err != nil {
		return
	}
	pmuType, err := strconv.ParseUint(typeStr, 10, 32)
	if err != nil {
		return
	}
	cfg := uint64(0) // default rcs0-busy config=0x0
	if evStr, err := readTrimmed("/sys/devices/i915/events/rcs0-busy"); err == nil {
		if strings.HasPrefix(evStr, "config=") {
			if v, err := strconv.ParseUint(strings.TrimPrefix(evStr, "config="), 0, 64); err == nil {
				cfg = v
			}
		}
	}

	attr := &unix.PerfEventAttr{
		Type:   uint32(pmuType),
		Size:   unix.PERF_ATTR_SIZE_VER0,
		Config: cfg,
	}
	fd, err := unix.PerfEventOpen(attr, -1, 0, -1, unix.PERF_FLAG_FD_CLOEXEC)
	if err != nil {
		return
	}
	p.pmuFD = fd
}

func (p *intelProbe) readPMUBusyLocked() (float64, bool) {
	p.initPMULocked()
	if p.pmuFD < 0 {
		return 0, false
	}
	readVal := func() (uint64, bool) {
		var buf [8]byte
		n, err := unix.Read(p.pmuFD, buf[:])
		if err != nil || n != 8 {
			return 0, false
		}
		return binary.LittleEndian.Uint64(buf[:]), true
	}

	now := time.Now()
	val, ok := readVal()
	if !ok {
		return 0, false
	}
	if !p.hasPrevPM {
		// Brief baseline sample so frame 1 (--once) gets a live reading
		time.Sleep(80 * time.Millisecond)
		now2 := time.Now()
		val2, ok2 := readVal()
		if !ok2 {
			p.prevPMUNs = val
			p.prevPMUAt = now
			p.hasPrevPM = true
			return 0, true
		}
		dtNs := float64(now2.Sub(now).Nanoseconds())
		p.prevPMUNs = val2
		p.prevPMUAt = now2
		p.hasPrevPM = true
		if dtNs > 0 && val2 >= val {
			return clampFloat(100.0*float64(val2-val)/dtNs, 0, 100), true
		}
		return 0, true
	}

	dtNs := float64(now.Sub(p.prevPMUAt).Nanoseconds())
	var util float64
	if dtNs > 0 && val >= p.prevPMUNs {
		util = clampFloat(100.0*float64(val-p.prevPMUNs)/dtNs, 0, 100)
	}
	p.prevPMUNs = val
	p.prevPMUAt = now
	return util, true
}

func (p *intelProbe) readRC6AwakeLocked(card string) (float64, bool) {
	rc6Paths := []string{
		filepath.Join(card, "power", "rc6_residency_ms"),
		filepath.Join(card, "gt", "gt0", "rc6_residency_ms"),
	}
	var rc6Path string
	var curMs uint64
	for _, rp := range rc6Paths {
		if v, ok := readUintFile(rp); ok {
			rc6Path = rp
			curMs = v
			break
		}
	}
	if rc6Path == "" {
		return 0, false
	}

	now := time.Now()
	if !p.hasPrevRC {
		time.Sleep(80 * time.Millisecond)
		now2 := time.Now()
		cur2, ok2 := readUintFile(rc6Path)
		if !ok2 {
			p.prevRC6Ms = curMs
			p.prevRC6At = now
			p.hasPrevRC = true
			return 0, false
		}
		dtMs := float64(now2.Sub(now).Microseconds()) / 1000.0
		p.prevRC6Ms = cur2
		p.prevRC6At = now2
		p.hasPrevRC = true
		if dtMs > 1 && cur2 >= curMs {
			return clampFloat(100.0*(1.0-float64(cur2-curMs)/dtMs), 0, 100), true
		}
		return 0, true
	}

	dtMs := float64(now.Sub(p.prevRC6At).Microseconds()) / 1000.0
	var awake float64
	if dtMs > 1 && curMs >= p.prevRC6Ms {
		awake = clampFloat(100.0*(1.0-float64(curMs-p.prevRC6Ms)/dtMs), 0, 100)
	}
	p.prevRC6Ms = curMs
	p.prevRC6At = now
	return awake, true
}

func (p *intelProbe) collect() (Stats, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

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

		// Tier 1: Exact hardware i915 PMU rcs0-busy (matches btop / intel_gpu_top 1:1 when cap_perfmon is granted)
		var util float64
		if pmuUtil, ok := p.readPMUBusyLocked(); ok {
			util = pmuUtil
		} else if awakePct, ok := p.readRC6AwakeLocked(card); ok {
			// Tier 2: Frequency-scaled RC6 active time (unprivileged hardware counter; accurate across idle & load)
			freqScale := 1.0
			if okMax && maxF > 0 {
				freqScale = clampFloat(cur/maxF, 0.15, 1.0)
			}
			util = clampFloat(awakePct*freqScale, 0, 100)
		} else if okMax && maxF > minF {
			// Tier 3: Pure dynamic frequency ratio fallback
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
			if uw, ok := readFloatFile(filepath.Join(hw, "power1_average")); ok && uw > 0 {
				power = uw / 1_000_000.0
				hasPow = true
			} else if uw, ok := readFloatFile(filepath.Join(hw, "power1_input")); ok && uw > 0 {
				power = uw / 1_000_000.0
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
