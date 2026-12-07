package gpu

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type nvidiaProbe struct {
	checked bool
	binPath string
}

func (n *nvidiaProbe) available() bool {
	if !n.checked {
		n.checked = true
		if p, err := exec.LookPath("nvidia-smi"); err == nil {
			n.binPath = p
		}
	}
	return n.binPath != ""
}

func (n *nvidiaProbe) collect() (Stats, bool) {
	if !n.available() {
		return Stats{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	out, err := exec.CommandContext(ctx, n.binPath,
		"--query-gpu=name,utilization.gpu,clocks.current.graphics,memory.used,memory.total,temperature.gpu,power.draw",
		"--format=csv,noheader,nounits",
	).Output()
	if err != nil {
		return Stats{}, false
	}
	return ParseNvidiaSMI(string(out))
}

// ParseNvidiaSMI parses CSV output from nvidia-smi --query-gpu=... --format=csv,noheader,nounits.
func ParseNvidiaSMI(raw string) (Stats, bool) {
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, ",")
		if len(parts) < 7 {
			continue
		}
		name := shortenGPUName(strings.TrimSpace(parts[0]))
		util, okUtil := parseFloatNA(parts[1])
		clk, _ := parseFloatNA(parts[2])
		memUsedMB, okUsed := parseFloatNA(parts[3])
		memTotalMB, okTot := parseFloatNA(parts[4])
		temp, okTemp := parseFloatNA(parts[5])
		power, okPow := parseFloatNA(parts[6])

		st := Stats{
			Available: true,
			Vendor:    "NVIDIA",
			Name:      name,
			UtilPct:   clampFloat(util, 0, 100),
			HasUtil:   okUtil,
			FreqMHz:   int(clk),
			TempC:     temp,
			HasTemp:   okTemp,
			PowerW:    power,
			HasPower:  okPow,
		}
		if okUsed && okTot && memTotalMB > 0 {
			st.VRAMUsed = uint64(memUsedMB * 1024 * 1024)
			st.VRAMTotal = uint64(memTotalMB * 1024 * 1024)
			st.HasVRAM = true
		}
		return st, true
	}
	return Stats{}, false
}

func parseFloatNA(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "N/A") || strings.Contains(strings.ToLower(s), "not supported") {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func shortenGPUName(raw string) string {
	s := raw
	for _, rem := range []string{"NVIDIA ", "GeForce ", "AMD ", "Radeon ", "Intel ", "Corporation "} {
		s = strings.ReplaceAll(s, rem, "")
	}
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 20 {
		s = s[:20]
	}
	if s == "" {
		return "GPU"
	}
	return s
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
