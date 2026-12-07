package ui

import (
	"math"
	"time"

	"github.com/astro1961/syswatch/internal/disk"
	"github.com/astro1961/syswatch/internal/gpu"
	"github.com/astro1961/syswatch/internal/sysinfo"
)

// DemoGenerator produces realistic animated telemetry for --demo mode.
type DemoGenerator struct {
	tick int
}

func NewDemoGenerator() *DemoGenerator {
	return &DemoGenerator{}
}

func gib(v float64) uint64 { return uint64(v * 1024 * 1024 * 1024) }
func mib(v float64) uint64 { return uint64(v * 1024 * 1024) }

func (d *DemoGenerator) Next() (sysinfo.Snapshot, gpu.Stats, disk.FragSnapshot, disk.IOStats) {
	d.tick++
	t := float64(d.tick)

	cpuPct := clampRange(42.0+9.0*math.Sin(t*0.35)+4.5*math.Cos(t*0.8), 8, 95)
	gpuPct := clampRange(68.0+8.0*math.Cos(t*0.28)+5.0*math.Sin(t*0.7), 12, 96)

	snap := sysinfo.Snapshot{
		Timestamp: time.Now(),
		Host: sysinfo.HostInfo{
			OS:       "Linux 6.14",
			CPUModel: "i7-13700K",
		},
		CPU: sysinfo.CPUStats{
			UsagePct: cpuPct,
			PerCorePct: []float64{
				clampRange(cpuPct*1.65+8*math.Sin(t*0.5), 10, 99),
				clampRange(cpuPct*1.40+10*math.Cos(t*0.4), 8, 96),
				clampRange(cpuPct*0.95+6*math.Sin(t*0.3), 4, 88),
				clampRange(cpuPct*0.75+5*math.Cos(t*0.6), 2, 82),
				clampRange(cpuPct*1.30+7*math.Sin(t*0.7), 6, 94),
				clampRange(cpuPct*0.35, 1, 45),
				clampRange(cpuPct*0.18, 0, 25),
				clampRange(cpuPct*0.08, 0, 12),
				clampRange(cpuPct*1.15+9*math.Cos(t*0.35), 5, 92),
				clampRange(cpuPct*0.85+4*math.Sin(t*0.45), 3, 78),
				clampRange(cpuPct*0.22, 0, 28),
				clampRange(cpuPct*0.06, 0, 10),
				clampRange(cpuPct*0.55+6*math.Sin(t*0.55), 2, 68),
				clampRange(cpuPct*0.15, 0, 20),
				clampRange(cpuPct*0.04, 0, 8),
				clampRange(cpuPct*0.02, 0, 5),
			},
			FreqGHz: 3.80 + 0.35*math.Sin(t*0.3),
			TempC:    54.0 + 3.0*math.Sin(t*0.2),
			HasTemp:  true,
			Load1:    1.42 + 0.12*math.Sin(t*0.25),
			Load5:    1.38,
			Load15:   1.15,
			HasLoad:  true,
			Cores:    16,
			Uptime:   4*24*time.Hour + 12*time.Hour + 19*time.Minute + time.Duration(d.tick)*time.Second,
		},
		Mem: sysinfo.MemStats{
			Total:      gib(16),
			Used:       gib(11.4),
			InUse:      gib(11.8),
			Cache:      gib(2.6),
			FileCache:  gib(2.2),
			Free:       gib(2.0),
			Available:  gib(4.2),
			SwapTotal:  gib(8),
			SwapUsed:   gib(1.2),
			FragPct:    9.4,
			HasFragPct: true,
		},
		TotalProcs:   184,
		TotalThreads: 1248,
		Processes: []sysinfo.ProcessInfo{
			{PID: 4102, Name: "chrome", Args: "/usr/bin/chromium", MemBytes: gib(4.2), CPUPct: 12.4},
			{PID: 1894, Name: "ollama", Args: "ollama serve", MemBytes: gib(3.1), CPUPct: 48.2},
			{PID: 8821, Name: "dockerd", Args: "/usr/bin/dockerd", MemBytes: gib(1.8), CPUPct: 6.1},
			{PID: 3310, Name: "code", Args: "/usr/share/code/code", MemBytes: gib(1.2), CPUPct: 4.0},
			{PID: 912, Name: "python3", Args: "python3 train.py", MemBytes: mib(820), CPUPct: 2.6},
			{PID: 405, Name: "node", Args: "node server.js", MemBytes: mib(410), CPUPct: 1.9},
			{PID: 1104, Name: "postgres", Args: "postgres -D /var/lib/pg", MemBytes: mib(310), CPUPct: 0.5},
			{PID: 771, Name: "kitty", Args: "kitty", MemBytes: mib(210), CPUPct: 0.2},
			{PID: 512, Name: "systemd", Args: "/sbin/init", MemBytes: mib(90), CPUPct: 0.1},
		},
	}

	gStats := gpu.Stats{
		Available: true,
		Vendor:    "NVIDIA",
		Name:      "RTX 4070",
		UtilPct:   gpuPct,
		HasUtil:   true,
		FreqMHz:   1950,
		TempC:     61.0 + 2.0*math.Cos(t*0.25),
		HasTemp:   true,
		VRAMUsed:  gib(4.1),
		VRAMTotal: gib(6.0),
		HasVRAM:   true,
		PowerW:    138.0 + 8.0*math.Sin(t*0.4),
		HasPower:  true,
	}

	cells := make([]disk.CellSummary, disk.DefaultBlocks)
	nCells := disk.DefaultBlocks
	livePos := (int(float64(nCells)*0.49) + d.tick*12) % int(float64(nCells)*0.76)
	for idx := 0; idx < nCells; idx++ {
		f := float64(idx) / float64(nCells)
		var occ float64
		var frag float64
		switch {
		case f < 0.185:
			if idx%29 != 0 {
				occ = 0.96
			} else {
				occ = 0.62
			}
		case f < 0.37:
			if (idx*17)%100 > 12 {
				occ = 0.92
			}
			if (f >= 0.234 && f <= 0.252) || (f >= 0.302 && f <= 0.316) || idx%37 == 5 {
				frag = 0.90
			}
		case f < 0.625:
			h := float64((idx*43+19)%100) / 100.0
			if (f >= 0.40 && f <= 0.454) || (f >= 0.508 && f <= 0.547) {
				occ = 0.95
			} else if h >= 0.16 {
				occ = 0.30 + 0.68*h
				if h > 0.72 || (f >= 0.464 && f <= 0.484) || (f >= 0.576 && f <= 0.598) {
					frag = 0.85
				}
			}
		case f < 0.79:
			if f >= 0.664 && f <= 0.718 {
				occ = 0.96
			} else {
				h := float64((idx*61+7)%100) / 100.0
				if h >= 0.48 {
					occ = 0.25 + 0.70*h
					if h > 0.80 {
						frag = 0.85
					}
				}
			}
		default:
			if (f >= 0.822 && f <= 0.825) || (f >= 0.874 && f <= 0.876) || (f >= 0.918 && f <= 0.920) {
				occ = 0.45
			}
		}
		live := idx >= livePos && idx <= livePos+10
		cells[idx] = disk.CellSummary{Occupancy: occ, FragRatio: frag, Live: live}
	}

	dSnap := disk.FragSnapshot{
		Volume: disk.Volume{
			Device:     "/dev/mapper/root",
			MountPoint: "/",
			FSType:     "btrfs",
			TotalBytes: gib(232),
			UsedBytes:  gib(166),
			FreeBytes:  gib(66),
		},
		ScanRoot:           "/home/demo",
		TotalBlocks:        disk.DefaultBlocks,
		Zoom:               1,
		Cells:              cells,
		TotalFiles:         18420,
		FragmentedFiles:    942,
		TotalFragments:     14820,
		FragmentedPct:      11.4,
		AvgExtentBytes:     mib(18.4),
		LargestExtentBytes: gib(4.2),
		Source:             "FIEMAP LIVE",
		LastUpdated:        time.Now(),
		TopFragmented: []disk.FileFragInfo{
			{Path: "/home/demo/.local/share/docker/overlay2/layer.db", SizeBytes: gib(3.4), Fragments: 412},
			{Path: "/home/demo/.cache/ollama/blobs/sha256-qwen32b", SizeBytes: gib(18.2), Fragments: 289},
			{Path: "/home/demo/.config/chromium/Default/History", SizeBytes: mib(142), Fragments: 164},
			{Path: "/var/log/journal/system.journal", SizeBytes: mib(512), Fragments: 128},
			{Path: "/home/demo/projects/app/.git/objects/pack/pack.pack", SizeBytes: mib(890), Fragments: 96},
		},
	}

	io := disk.IOStats{
		ReadMBs:  12.4 + 4.0*math.Sin(t*0.5),
		WriteMBs: 45.2 + 12.0*math.Cos(t*0.4),
	}
	return snap, gStats, dSnap, io
}

func (d *DemoGenerator) SeedHistory(n int) (cpuHist, gpuHist []float64) {
	cpuHist = make([]float64, n)
	gpuHist = make([]float64, n)
	for i := 0; i < n; i++ {
		fi := float64(i)
		cpuHist[i] = clampRange(0.28+0.14*math.Sin(fi/9.0)+0.10*math.Sin(fi/3.4)+
			0.38*math.Exp(-math.Pow((fi-72)/9.0, 2))+
			0.32*math.Exp(-math.Pow((fi-140)/8.0, 2)), 0.06, 0.94)
		gpuHist[i] = clampRange(0.38+0.14*math.Cos(fi/10.5)+0.09*math.Sin(fi/3.8)+
			0.36*math.Exp(-math.Pow((fi-54)/10.0, 2))+
			0.34*math.Exp(-math.Pow((fi-122)/9.0, 2)), 0.08, 0.94)
	}
	return cpuHist, gpuHist
}

func clampRange(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
