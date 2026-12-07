//go:build linux

package sysinfo

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	dockerCgroupRe = regexp.MustCompile(`docker[-/]([0-9a-f]{64})`)
	vmRSSRe        = regexp.MustCompile(`(?m)^VmRSS:\s+(\d+)`)
	threadsRe      = regexp.MustCompile(`(?m)^Threads:\s+(\d+)`)
)

type coreTicks struct {
	busy  uint64
	total uint64
}

type linuxCollector struct {
	mu           sync.Mutex
	host         HostInfo
	prevCPUBusy  uint64
	prevCPUTotal uint64
	prevCores    []coreTicks
	hasPrevCPU   bool
	prevProcTime map[int]uint64
	prevSampleAt time.Time
}

// NewCollector returns a Linux /proc and /sys telemetry collector.
func NewCollector() Collector {
	return &linuxCollector{
		host:         detectHostInfoLinux(),
		prevProcTime: make(map[int]uint64),
	}
}

func (c *linuxCollector) Collect() (Snapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	mem, err := readMemInfoLinux()
	if err != nil {
		return Snapshot{}, err
	}
	if frag, ok := readBuddyFragPctLinux(); ok {
		mem.FragPct = frag
		mem.HasFragPct = true
	}

	busy, total, coreCur, err := readCPUStatFullLinux()
	if err != nil {
		return Snapshot{}, err
	}
	cores := len(coreCur)
	if cores == 0 {
		cores = runtime.NumCPU()
	}
	var usagePct float64
	var deltaTotal uint64
	var perCorePct []float64
	if c.hasPrevCPU && total > c.prevCPUTotal {
		deltaTotal = total - c.prevCPUTotal
		deltaBusy := busy - c.prevCPUBusy
		usagePct = 100.0 * float64(deltaBusy) / float64(deltaTotal)
		perCorePct = computePerCorePct(c.prevCores, coreCur)
	} else {
		// Short initial baseline sample so the first frame isn't always 0%
		time.Sleep(120 * time.Millisecond)
		b2, t2, c2, err2 := readCPUStatFullLinux()
		if err2 == nil && t2 > total {
			deltaTotal = t2 - total
			usagePct = 100.0 * float64(b2-busy) / float64(deltaTotal)
			perCorePct = computePerCorePct(coreCur, c2)
			busy, total, coreCur = b2, t2, c2
			if len(coreCur) > 0 {
				cores = len(coreCur)
			}
		}
	}
	c.prevCPUBusy = busy
	c.prevCPUTotal = total
	c.prevCores = coreCur
	c.hasPrevCPU = true

	l1, l5, l15, hasLoad := readLoadAvgLinux()
	temp, hasTemp := readCPUTempLinux()
	cpu := CPUStats{
		UsagePct:   clamp(usagePct, 0, 100),
		PerCorePct: perCorePct,
		BusyCore:   clamp(usagePct, 0, 100) / 100.0 * float64(cores),
		Cores:      cores,
		FreqGHz:    readCPUFreqGHzLinux(),
		TempC:      temp,
		HasTemp:    hasTemp,
		Load1:      l1,
		Load5:      l5,
		Load15:     l15,
		HasLoad:    hasLoad,
		Uptime:     readUptimeLinux(),
	}

	procs, totalThreads, nextProcTimes := readProcessesLinux(c.prevProcTime, deltaTotal, cores)
	c.prevProcTime = nextProcTimes
	c.prevSampleAt = now

	return Snapshot{
		Timestamp:    now,
		Host:         c.host,
		Mem:          mem,
		CPU:          cpu,
		Processes:    procs,
		TotalProcs:   len(procs),
		TotalThreads: totalThreads,
	}, nil
}

func detectHostInfoLinux() HostInfo {
	osStr := "Linux"
	if data, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		rel := strings.TrimSpace(string(data))
		parts := strings.Split(rel, ".")
		if len(parts) >= 2 {
			osStr = fmt.Sprintf("Linux %s.%s", parts[0], parts[1])
		} else if rel != "" {
			osStr = "Linux " + rel
		}
	}
	return HostInfo{
		OS:       osStr,
		CPUModel: shortenCPUModel(readCPUModelLinux()),
	}
}

func readCPUModelLinux() string {
	data, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return fmt.Sprintf("%d-core CPU", runtime.NumCPU())
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "model name") {
			if idx := strings.Index(line, ":"); idx != -1 {
				return strings.TrimSpace(line[idx+1:])
			}
		}
	}
	return fmt.Sprintf("%d-core CPU", runtime.NumCPU())
}

func shortenCPUModel(raw string) string {
	s := raw
	for _, rem := range []string{"(R)", "(TM)", "CPU", "Processor", "Intel", "AMD", "Core", "with Radeon Graphics"} {
		s = strings.ReplaceAll(s, rem, "")
	}
	if idx := strings.Index(s, "@"); idx != -1 {
		s = s[:idx]
	}
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 22 {
		s = s[:22]
	}
	if s == "" {
		return "CPU"
	}
	return s
}

// ParseMemInfo parses the contents of Linux /proc/meminfo.
func ParseMemInfo(content string) (MemStats, error) {
	vals := make(map[string]uint64, 48)
	for _, line := range strings.Split(content, "\n") {
		idx := strings.Index(line, ":")
		if idx == -1 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		fields := strings.Fields(line[idx+1:])
		if len(fields) == 0 {
			continue
		}
		v, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			continue
		}
		vals[key] = v * 1024
	}
	total := vals["MemTotal"]
	if total == 0 {
		return MemStats{}, fmt.Errorf("missing MemTotal in /proc/meminfo")
	}
	free := vals["MemFree"]
	cache := vals["Buffers"] + vals["Cached"] + vals["SReclaimable"]
	shmem := vals["Shmem"]
	var fileCache uint64
	if cache > shmem {
		fileCache = cache - shmem
	}
	var used uint64
	if total > free+cache {
		used = total - free - cache
	}
	avail := vals["MemAvailable"]
	var inUse uint64
	if avail > 0 && total >= avail {
		// Match modern Linux `btop` / `free -h` semantics: Used = MemTotal - MemAvailable
		inUse = total - avail
	} else {
		inUse = used + shmem
		if inUse > total {
			inUse = total
		}
		avail = free + fileCache
	}
	swapTotal := vals["SwapTotal"]
	var swapUsed uint64
	if swapTotal > vals["SwapFree"] {
		swapUsed = swapTotal - vals["SwapFree"]
	}
	return MemStats{
		Total:     total,
		Free:      free,
		Cache:     cache,
		Shmem:     shmem,
		FileCache: fileCache,
		Used:      used,
		InUse:     inUse,
		Available: avail,
		SwapTotal: swapTotal,
		SwapUsed:  swapUsed,
	}, nil
}

func readMemInfoLinux() (MemStats, error) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return MemStats{}, err
	}
	return ParseMemInfo(string(b))
}

// ParseBuddyInfoFrag computes a real physical memory fragmentation score (0..100%)
// from Linux /proc/buddyinfo: percentage of free pages trapped in small orders (0..3, <=32KB).
func ParseBuddyInfoFrag(content string) (float64, bool) {
	var totalPages uint64
	var smallPages uint64
	for _, line := range strings.Split(content, "\n") {
		if !strings.Contains(line, "zone") {
			continue
		}
		fields := strings.Fields(line)
		// Format: Node 0, zone Normal n0 n1 n2 ...
		zIdx := -1
		for i, f := range fields {
			if f == "zone" && i+1 < len(fields) {
				zIdx = i + 2
				break
			}
		}
		if zIdx < 0 || zIdx >= len(fields) {
			continue
		}
		for order, f := range fields[zIdx:] {
			cnt, err := strconv.ParseUint(f, 10, 64)
			if err != nil {
				continue
			}
			pages := cnt << uint(order)
			totalPages += pages
			if order <= 3 {
				smallPages += pages
			}
		}
	}
	if totalPages == 0 {
		return 0, false
	}
	return 100.0 * float64(smallPages) / float64(totalPages), true
}

func readBuddyFragPctLinux() (float64, bool) {
	b, err := os.ReadFile("/proc/buddyinfo")
	if err != nil {
		return 0, false
	}
	return ParseBuddyInfoFrag(string(b))
}

// ParseCPUStat parses aggregate busy/total jiffies and core count from /proc/stat.
func ParseCPUStat(content string) (busy uint64, total uint64, cores int, err error) {
	lines := strings.Split(content, "\n")
	var found bool
	for _, line := range lines {
		if strings.HasPrefix(line, "cpu ") {
			fields := strings.Fields(line)[1:]
			limit := min(10, len(fields))
			var ticks [10]uint64
			for i := 0; i < limit; i++ {
				v, _ := strconv.ParseUint(fields[i], 10, 64)
				ticks[i] = v
				total += v
			}
			// idle = ticks[3], iowait = ticks[4]
			idle := ticks[3] + ticks[4]
			if total > idle {
				busy = total - idle
			}
			found = true
		} else if len(line) > 3 && strings.HasPrefix(line, "cpu") && line[3] >= '0' && line[3] <= '9' {
			cores++
		}
	}
	if !found {
		return 0, 0, 0, fmt.Errorf("missing cpu line in /proc/stat")
	}
	if cores == 0 {
		cores = runtime.NumCPU()
	}
	return busy, total, cores, nil
}

func readCPUStatFullLinux() (uint64, uint64, []coreTicks, error) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, nil, err
	}
	return parseCPUStatFull(string(b))
}

func parseCPUStatFull(content string) (busy uint64, total uint64, cores []coreTicks, err error) {
	lines := strings.Split(content, "\n")
	var found bool
	for _, line := range lines {
		if strings.HasPrefix(line, "cpu ") {
			busy, total = parseCPUTickLine(line)
			found = true
		} else if len(line) > 3 && strings.HasPrefix(line, "cpu") && line[3] >= '0' && line[3] <= '9' {
			cb, ct := parseCPUTickLine(line)
			cores = append(cores, coreTicks{busy: cb, total: ct})
		}
	}
	if !found {
		return 0, 0, nil, fmt.Errorf("missing cpu line in /proc/stat")
	}
	return busy, total, cores, nil
}

func parseCPUTickLine(line string) (busy uint64, total uint64) {
	fields := strings.Fields(line)
	if len(fields) < 5 {
		return 0, 0
	}
	vals := fields[1:]
	limit := min(10, len(vals))
	var ticks [10]uint64
	for i := 0; i < limit; i++ {
		v, _ := strconv.ParseUint(vals[i], 10, 64)
		ticks[i] = v
		total += v
	}
	idle := ticks[3] + ticks[4]
	if total > idle {
		busy = total - idle
	}
	return busy, total
}

func computePerCorePct(prev, cur []coreTicks) []float64 {
	if len(prev) == 0 || len(prev) != len(cur) {
		return nil
	}
	out := make([]float64, len(cur))
	for i := range cur {
		if cur[i].total > prev[i].total && cur[i].busy >= prev[i].busy {
			dt := cur[i].total - prev[i].total
			db := cur[i].busy - prev[i].busy
			out[i] = clamp(100.0*float64(db)/float64(dt), 0, 100)
		}
	}
	return out
}

func readCPUFreqGHzLinux() float64 {
	// Prefer average scaling_cur_freq from sysfs
	matches, _ := filepath.Glob("/sys/devices/system/cpu/cpu[0-9]*/cpufreq/scaling_cur_freq")
	var sum float64
	var n int
	for _, p := range matches {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		khz, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
		if err == nil && khz > 0 {
			sum += khz / 1_000_000.0
			n++
		}
	}
	if n > 0 {
		return sum / float64(n)
	}
	// Fallback to /proc/cpuinfo cpu MHz
	if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "cpu MHz") {
				if idx := strings.Index(line, ":"); idx != -1 {
					if mhz, err := strconv.ParseFloat(strings.TrimSpace(line[idx+1:]), 64); err == nil {
						sum += mhz / 1000.0
						n++
					}
				}
			}
		}
	}
	if n > 0 {
		return sum / float64(n)
	}
	return 0
}

func readCPUTempLinux() (float64, bool) {
	// Prefer coretemp / k10temp / zenpower hwmon sensors
	hwmons, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
	for _, dir := range hwmons {
		nameB, err := os.ReadFile(filepath.Join(dir, "name"))
		if err != nil {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(string(nameB)))
		if name == "coretemp" || name == "k10temp" || name == "zenpower" || name == "acpitz" {
			if tB, err := os.ReadFile(filepath.Join(dir, "temp1_input")); err == nil {
				if mc, err := strconv.ParseFloat(strings.TrimSpace(string(tB)), 64); err == nil && mc > 0 {
					return mc / 1000.0, true
				}
			}
		}
	}
	// Fallback to thermal_zone*
	zones, _ := filepath.Glob("/sys/class/thermal/thermal_zone*")
	for _, z := range zones {
		typeB, _ := os.ReadFile(filepath.Join(z, "type"))
		t := strings.ToLower(strings.TrimSpace(string(typeB)))
		if strings.Contains(t, "x86_pkg") || strings.Contains(t, "cpu") || strings.Contains(t, "acpitz") {
			if tB, err := os.ReadFile(filepath.Join(z, "temp")); err == nil {
				if mc, err := strconv.ParseFloat(strings.TrimSpace(string(tB)), 64); err == nil && mc > 0 {
					return mc / 1000.0, true
				}
			}
		}
	}
	return 0, false
}

func readLoadAvgLinux() (float64, float64, float64, bool) {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0, 0, 0, false
	}
	f := strings.Fields(string(b))
	if len(f) < 3 {
		return 0, 0, 0, false
	}
	l1, _ := strconv.ParseFloat(f[0], 64)
	l5, _ := strconv.ParseFloat(f[1], 64)
	l15, _ := strconv.ParseFloat(f[2], 64)
	return l1, l5, l15, true
}

func readUptimeLinux() time.Duration {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	sec, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0
	}
	return time.Duration(sec * float64(time.Second))
}

func readProcessesLinux(prevTimes map[int]uint64, deltaTotal uint64, cores int) ([]ProcessInfo, int, map[int]uint64) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, 0, prevTimes
	}
	me := os.Getpid()
	nextTimes := make(map[int]uint64, len(entries))
	procs := make([]ProcessInfo, 0, 256)
	totalThreads := 0

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == me {
			continue
		}
		pdir := "/proc/" + e.Name()
		statusB, err := os.ReadFile(pdir + "/status")
		if err != nil {
			continue
		}
		threads := 1
		if tm := threadsRe.FindSubmatch(statusB); tm != nil {
			if tv, err := strconv.Atoi(string(tm[1])); err == nil && tv > 0 {
				threads = tv
			}
		}
		totalThreads += threads

		rm := vmRSSRe.FindSubmatch(statusB)
		if rm == nil {
			continue
		}
		rssKB, err := strconv.ParseUint(string(rm[1]), 10, 64)
		if err != nil || rssKB == 0 {
			continue
		}

		commB, _ := os.ReadFile(pdir + "/comm")
		comm := strings.TrimSpace(string(commB))
		cmdB, _ := os.ReadFile(pdir + "/cmdline")
		args := strings.TrimSpace(string(bytes.ReplaceAll(cmdB, []byte{0}, []byte{' '})))
		if args == "" {
			args = comm
		}
		cgB, _ := os.ReadFile(pdir + "/cgroup")
		var cid string
		if m := dockerCgroupRe.FindSubmatch(cgB); m != nil {
			cid = string(m[1])
		}
		cwd, _ := os.Readlink(pdir + "/cwd")

		var cpuPct float64
		if pt, ok := readProcJiffiesLinux(pdir + "/stat"); ok {
			nextTimes[pid] = pt
			if prev, had := prevTimes[pid]; had && deltaTotal > 0 && pt >= prev {
				cpuPct = 100.0 * float64(pt-prev) / float64(deltaTotal) * float64(cores)
			}
		}

		procs = append(procs, ProcessInfo{
			PID:         pid,
			Name:        comm,
			Args:        args,
			CWD:         cwd,
			ContainerID: cid,
			MemBytes:    rssKB * 1024,
			CPUPct:      cpuPct,
			Threads:     threads,
		})
	}
	return procs, totalThreads, nextTimes
}

func readProcJiffiesLinux(statPath string) (uint64, bool) {
	b, err := os.ReadFile(statPath)
	if err != nil {
		return 0, false
	}
	// comm is wrapped in parentheses and may contain spaces; skip to last ')'
	s := string(b)
	rp := strings.LastIndex(s, ")")
	if rp < 0 || rp+2 >= len(s) {
		return 0, false
	}
	fields := strings.Fields(s[rp+2:])
	// After ") ", field[0] is state (field 3), so utime (14) = fields[11], stime (15) = fields[12]
	if len(fields) < 13 {
		return 0, false
	}
	utime, err1 := strconv.ParseUint(fields[11], 10, 64)
	stime, err2 := strconv.ParseUint(fields[12], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return utime + stime, true
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
