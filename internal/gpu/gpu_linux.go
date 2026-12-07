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

	// Card-bound Intel i915 PMU rcs0-busy via perf_event_open (Render busy %)
	pmuCard   string
	pmuTried  bool
	pmuFD     int
	prevPMUNs uint64
	prevPMUAt time.Time
	hasPrevPM bool

	// Independent hardware RC6 non-sleep residency counter (GT awake %)
	rc6Card   string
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

func (c *linuxCollector) Close() error {
	return c.intel.close()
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
			HasUtil:   okUtil,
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

func (p *intelProbe) close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pmuFD >= 0 {
		err := unix.Close(p.pmuFD)
		p.pmuFD = -1
		p.hasPrevPM = false
		return err
	}
	return nil
}

// resolveIntelPMUDir locates the sysfs PMU directory bound to the specific DRM card's PCI device.
func resolveIntelPMUDir(card string, intelCardCount int) string {
	devLink := filepath.Join(card, "device")
	if resolved, err := filepath.EvalSymlinks(devLink); err == nil {
		pciAddr := filepath.Base(resolved) // e.g. "0000:00:02.0"
		if pciAddr != "" {
			// Modern Linux names per-adapter i915 PMUs as /sys/devices/i915_0000_00_02.0
			specific := filepath.Join("/sys/devices", "i915_"+strings.ReplaceAll(pciAddr, ":", "_"))
			if _, err := os.Stat(filepath.Join(specific, "type")); err == nil {
				return specific
			}
		}
	}
	// Classic single-adapter PMU path /sys/devices/i915 is safe only when a single Intel card exists
	if intelCardCount == 1 {
		if _, err := os.Stat("/sys/devices/i915/type"); err == nil {
			return "/sys/devices/i915"
		}
	}
	return ""
}

// parseFirstCPU parses a Linux sysfs cpumask string (e.g. "0", "2-7", "4,8") and returns the first valid CPU ID.
func parseFirstCPU(mask string) int {
	mask = strings.TrimSpace(mask)
	if mask == "" {
		return 0
	}
	if idx := strings.IndexAny(mask, ",-"); idx != -1 {
		mask = mask[:idx]
	}
	if cpu, err := strconv.Atoi(strings.TrimSpace(mask)); err == nil && cpu >= 0 {
		return cpu
	}
	return 0
}

func (p *intelProbe) ensurePMULocked(card string, intelCardCount int) {
	if p.pmuCard == card && p.pmuTried {
		return
	}
	if p.pmuFD >= 0 {
		_ = unix.Close(p.pmuFD)
		p.pmuFD = -1
		p.hasPrevPM = false
	}
	p.pmuCard = card
	p.pmuTried = true

	pmuDir := resolveIntelPMUDir(card, intelCardCount)
	if pmuDir == "" {
		return
	}
	typeStr, err := readTrimmed(filepath.Join(pmuDir, "type"))
	if err != nil {
		return
	}
	pmuType, err := strconv.ParseUint(typeStr, 10, 32)
	if err != nil {
		return
	}
	evStr, err := readTrimmed(filepath.Join(pmuDir, "events", "rcs0-busy"))
	if err != nil {
		return
	}
	cfg := uint64(0)
	if strings.HasPrefix(evStr, "config=") {
		v, err := strconv.ParseUint(strings.TrimPrefix(evStr, "config="), 0, 64)
		if err != nil {
			return
		}
		cfg = v
	}

	cpuID := 0
	if mask, err := readTrimmed(filepath.Join(pmuDir, "cpumask")); err == nil {
		cpuID = parseFirstCPU(mask)
	}

	attr := &unix.PerfEventAttr{
		Type:   uint32(pmuType),
		Size:   unix.PERF_ATTR_SIZE_VER0,
		Config: cfg,
	}
	fd, err := unix.PerfEventOpen(attr, -1, cpuID, -1, unix.PERF_FLAG_FD_CLOEXEC)
	if err != nil {
		return
	}
	p.pmuFD = fd
}

// readPMUBusyLocked reads non-blocking delta of Intel i915 rcs0-busy (Render engine busy %).
// First call records the baseline and returns hasVal=false; subsequent calls compute exact deltas.
func (p *intelProbe) readPMUBusyLocked(card string, intelCardCount int) (util float64, hasVal bool) {
	p.ensurePMULocked(card, intelCardCount)
	if p.pmuFD < 0 {
		return 0, false
	}
	var buf [8]byte
	n, err := unix.Read(p.pmuFD, buf[:])
	if err != nil || n != 8 {
		return 0, false
	}
	val := binary.LittleEndian.Uint64(buf[:])
	now := time.Now()
	if !p.hasPrevPM {
		p.prevPMUNs = val
		p.prevPMUAt = now
		p.hasPrevPM = true
		return 0, false
	}
	dtNs := float64(now.Sub(p.prevPMUAt).Nanoseconds())
	if dtNs > 0 && val >= p.prevPMUNs {
		util = clampFloat(100.0*float64(val-p.prevPMUNs)/dtNs, 0, 100)
		hasVal = true
	}
	p.prevPMUNs = val
	p.prevPMUAt = now
	return util, hasVal
}

// readRC6AwakeLocked reads non-blocking delta of hardware RC6 non-sleep residency (GT awake %).
// First call records the baseline and returns hasVal=false; subsequent calls compute exact deltas.
func (p *intelProbe) readRC6AwakeLocked(card string) (awake float64, hasVal bool) {
	if p.rc6Card != card {
		p.rc6Card = card
		p.hasPrevRC = false
	}
	rc6Paths := []string{
		filepath.Join(card, "power", "rc6_residency_ms"),
		filepath.Join(card, "gt", "gt0", "rc6_residency_ms"),
	}
	var curMs uint64
	var found bool
	for _, rp := range rc6Paths {
		if v, ok := readUintFile(rp); ok {
			curMs = v
			found = true
			break
		}
	}
	if !found {
		return 0, false
	}
	now := time.Now()
	if !p.hasPrevRC {
		p.prevRC6Ms = curMs
		p.prevRC6At = now
		p.hasPrevRC = true
		return 0, false
	}
	dtMs := float64(now.Sub(p.prevRC6At).Microseconds()) / 1000.0
	if dtMs > 1 && curMs >= p.prevRC6Ms {
		awake = clampFloat(100.0*(1.0-float64(curMs-p.prevRC6Ms)/dtMs), 0, 100)
		hasVal = true
	}
	p.prevRC6Ms = curMs
	p.prevRC6At = now
	return awake, hasVal
}

func (p *intelProbe) collect() (Stats, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	allCards, _ := filepath.Glob("/sys/class/drm/card[0-9]*")
	var intelCards []string
	for _, card := range allCards {
		if strings.Contains(filepath.Base(card), "-") {
			continue
		}
		vendor, err := readTrimmed(filepath.Join(card, "device", "vendor"))
		if err == nil && strings.EqualFold(vendor, "0x8086") {
			intelCards = append(intelCards, card)
		}
	}
	if len(intelCards) == 0 {
		return Stats{}, false
	}

	card := intelCards[0]
	dev := filepath.Join(card, "device")

	// Read real current hardware clock in MHz (no min/max heuristic scaling)
	curFreq, okCur := firstFloat(
		filepath.Join(card, "gt_act_freq_mhz"),
		filepath.Join(card, "gt/gt0/rps_act_freq_mhz"),
		filepath.Join(card, "gt_cur_freq_mhz"),
		filepath.Join(card, "gt/gt0/rps_cur_freq_mhz"),
	)

	// Genuine Render engine busy% strictly from Intel i915 PMU rcs0-busy (no blended fallback)
	util, hasUtil := p.readPMUBusyLocked(card, len(intelCards))

	// Independently expose hardware RC6 non-sleep residency as "GT awake"
	gtAwake, hasGTAwake := p.readRC6AwakeLocked(card)

	if !okCur && !hasUtil && !hasGTAwake {
		return Stats{}, false
	}

	temp, hasTemp, power, hasPow := readCardHwmon(dev)
	st := Stats{
		Available:  true,
		Vendor:     "Intel",
		Name:       "Intel iGPU",
		UtilPct:    util,
		HasUtil:    hasUtil,
		GTAwakePct: gtAwake,
		HasGTAwake: hasGTAwake,
		FreqMHz:    int(curFreq),
		TempC:      temp,
		HasTemp:    hasTemp,
		PowerW:     power,
		HasPower:   hasPow,
	}
	if hasUtil {
		st.UtilLabel = "Render"
	}
	return st, true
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
