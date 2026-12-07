//go:build windows

package sysinfo

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	modKernel32              = windows.NewLazySystemDLL("kernel32.dll")
	modPsapi                 = windows.NewLazySystemDLL("psapi.dll")
	procGlobalMemoryStatusEx = modKernel32.NewProc("GlobalMemoryStatusEx")
	procGetSystemTimes       = modKernel32.NewProc("GetSystemTimes")
	procGetTickCount64       = modKernel32.NewProc("GetTickCount64")
	procGetPerformanceInfo   = modPsapi.NewProc("GetPerformanceInfo")
	procGetProcessMemoryInfo = modPsapi.NewProc("GetProcessMemoryInfo")
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type performanceInformation struct {
	CB                uint32
	CommitTotal       uintptr
	CommitLimit       uintptr
	CommitPeak        uintptr
	PhysicalTotal     uintptr
	PhysicalAvailable uintptr
	SystemCache       uintptr
	KernelTotal       uintptr
	KernelPaged       uintptr
	KernelNonpaged    uintptr
	PageSize          uintptr
	HandleCount       uint32
	ProcessCount      uint32
	ThreadCount       uint32
}

type processMemoryCounters struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

type windowsCollector struct {
	mu           sync.Mutex
	host         HostInfo
	prevIdle     uint64
	prevKernel   uint64
	prevUser     uint64
	hasPrevCPU   bool
	prevProcTime map[int]uint64
	load1        float64
	load5        float64
	load15       float64
}

// NewCollector returns a Windows Win32 telemetry collector (zero CGo).
func NewCollector() Collector {
	return &windowsCollector{
		host:         detectHostInfoWindows(),
		prevProcTime: make(map[int]uint64),
	}
}

func (c *windowsCollector) Collect() (Snapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	mem, err := readMemInfoWindows()
	if err != nil {
		return Snapshot{}, err
	}

	idle, kernel, user, err := readSystemTimesWindows()
	if err != nil {
		return Snapshot{}, err
	}
	var usagePct float64
	var deltaTotal uint64
	if !c.hasPrevCPU {
		time.Sleep(120 * time.Millisecond)
		i2, k2, u2, err2 := readSystemTimesWindows()
		if err2 == nil {
			dIdle := i2 - idle
			dTotal := (k2 - kernel) + (u2 - user)
			if dTotal > 0 && dTotal >= dIdle {
				deltaTotal = dTotal
				usagePct = 100.0 * float64(dTotal-dIdle) / float64(dTotal)
			}
			idle, kernel, user = i2, k2, u2
		}
	} else {
		dIdle := idle - c.prevIdle
		dTotal := (kernel - c.prevKernel) + (user - c.prevUser)
		if dTotal > 0 && dTotal >= dIdle {
			deltaTotal = dTotal
			usagePct = 100.0 * float64(dTotal-dIdle) / float64(dTotal)
		}
	}
	c.prevIdle, c.prevKernel, c.prevUser = idle, kernel, user
	c.hasPrevCPU = true

	cores := runtime.NumCPU()
	busyCores := (usagePct / 100.0) * float64(cores)
	if c.load1 == 0 {
		c.load1, c.load5, c.load15 = busyCores, busyCores, busyCores
	} else {
		c.load1 = c.load1*0.98 + busyCores*0.02
		c.load5 = c.load5*0.996 + busyCores*0.004
		c.load15 = c.load15*0.998 + busyCores*0.002
	}

	r1, _, _ := procGetTickCount64.Call()
	uptime := time.Duration(uint64(r1)) * time.Millisecond

	cpu := CPUStats{
		UsagePct: clamp(usagePct, 0, 100),
		BusyCore: busyCores,
		Cores:    cores,
		FreqGHz:  readCPUFreqGHzWindows(),
		Load1:    c.load1,
		Load5:    c.load5,
		Load15:   c.load15,
		HasLoad:  true,
		Uptime:   uptime,
	}

	procs, totalThreads, nextProcTimes := readProcessesWindows(c.prevProcTime, deltaTotal, cores)
	c.prevProcTime = nextProcTimes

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

func detectHostInfoWindows() HostInfo {
	osName := "Windows"
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE)
	if err == nil {
		defer k.Close()
		if prod, _, err := k.GetStringValue("ProductName"); err == nil && prod != "" {
			osName = strings.TrimPrefix(prod, "Microsoft ")
		}
	}
	cpuModel := fmt.Sprintf("%d-core CPU", runtime.NumCPU())
	ck, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err == nil {
		defer ck.Close()
		if name, _, err := ck.GetStringValue("ProcessorNameString"); err == nil && name != "" {
			cpuModel = shortenCPUModelWin(name)
		}
	}
	return HostInfo{OS: osName, CPUModel: cpuModel}
}

func shortenCPUModelWin(raw string) string {
	s := raw
	for _, rem := range []string{"(R)", "(TM)", "CPU", "Processor", "Intel", "AMD", "Core"} {
		s = strings.ReplaceAll(s, rem, "")
	}
	if idx := strings.Index(s, "@"); idx != -1 {
		s = s[:idx]
	}
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 22 {
		s = s[:22]
	}
	return s
}

func readCPUFreqGHzWindows() float64 {
	ck, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err != nil {
		return 0
	}
	defer ck.Close()
	mhz, _, err := ck.GetIntegerValue("~MHz")
	if err != nil || mhz == 0 {
		return 0
	}
	return float64(mhz) / 1000.0
}

func readMemInfoWindows() (MemStats, error) {
	var ms memoryStatusEx
	ms.Length = uint32(unsafe.Sizeof(ms))
	r1, _, err := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms)))
	if r1 == 0 {
		return MemStats{}, err
	}
	total := ms.TotalPhys
	avail := ms.AvailPhys
	var used uint64
	if total > avail {
		used = total - avail
	}

	var fileCache uint64
	var swapTotal uint64
	var swapUsed uint64

	var pi performanceInformation
	pi.CB = uint32(unsafe.Sizeof(pi))
	if ok, _, _ := procGetPerformanceInfo.Call(uintptr(unsafe.Pointer(&pi)), uintptr(pi.CB)); ok != 0 {
		pageSize := uint64(pi.PageSize)
		fileCache = uint64(pi.SystemCache) * pageSize
		commitLimit := uint64(pi.CommitLimit) * pageSize
		commitTotal := uint64(pi.CommitTotal) * pageSize
		physTotal := uint64(pi.PhysicalTotal) * pageSize
		if commitLimit > physTotal {
			swapTotal = commitLimit - physTotal
		}
		if commitTotal > used {
			swapUsed = commitTotal - used
			if swapUsed > swapTotal {
				swapUsed = swapTotal
			}
		}
	}
	var free uint64
	if avail > fileCache {
		free = avail - fileCache
	}
	return MemStats{
		Total:     total,
		Free:      free,
		Cache:     fileCache,
		FileCache: fileCache,
		Used:      used,
		InUse:     used,
		Available: avail,
		SwapTotal: swapTotal,
		SwapUsed:  swapUsed,
	}, nil
}

func filetimeToUint64(ft windows.Filetime) uint64 {
	return (uint64(ft.HighDateTime) << 32) | uint64(ft.LowDateTime)
}

func readSystemTimesWindows() (uint64, uint64, uint64, error) {
	var idle, kernel, user windows.Filetime
	r1, _, err := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	)
	if r1 == 0 {
		return 0, 0, 0, err
	}
	return filetimeToUint64(idle), filetimeToUint64(kernel), filetimeToUint64(user), nil
}

func readProcessesWindows(prevTimes map[int]uint64, deltaTotal uint64, cores int) ([]ProcessInfo, int, map[int]uint64) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, 0, prevTimes
	}
	defer windows.CloseHandle(snap)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil, 0, prevTimes
	}

	me := os.Getpid()
	nextTimes := make(map[int]uint64, 256)
	procs := make([]ProcessInfo, 0, 256)
	totalThreads := 0

	for {
		pid := int(entry.ProcessID)
		threads := int(entry.Threads)
		if threads < 1 {
			threads = 1
		}
		totalThreads += threads

		if pid > 0 && pid != me {
			exeName := windows.UTF16ToString(entry.ExeFile[:])
			shortName := strings.TrimSuffix(exeName, ".exe")
			shortName = strings.TrimSuffix(shortName, ".EXE")

			var memBytes uint64
			var fullPath string
			var cpuPct float64

			h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
			if err == nil {
				var pmc processMemoryCounters
				pmc.CB = uint32(unsafe.Sizeof(pmc))
				if r1, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&pmc)), uintptr(pmc.CB)); r1 != 0 {
					memBytes = uint64(pmc.WorkingSetSize)
				}
				var buf [1024]uint16
				sz := uint32(len(buf))
				if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &sz); err == nil && sz > 0 {
					fullPath = windows.UTF16ToString(buf[:sz])
				}
				var ct, et, kt, ut windows.Filetime
				if err := windows.GetProcessTimes(h, &ct, &et, &kt, &ut); err == nil {
					pt := filetimeToUint64(kt) + filetimeToUint64(ut)
					nextTimes[pid] = pt
					if prev, had := prevTimes[pid]; had && deltaTotal > 0 && pt >= prev {
						cpuPct = 100.0 * float64(pt-prev) / float64(deltaTotal) * float64(cores)
					}
				}
				windows.CloseHandle(h)
			}

			if memBytes > 0 {
				args := fullPath
				if args == "" {
					args = exeName
				}
				procs = append(procs, ProcessInfo{
					PID:      pid,
					Name:     shortName,
					Args:     filepath.ToSlash(args),
					MemBytes: memBytes,
					CPUPct:   cpuPct,
					Threads:  threads,
				})
			}
		}

		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	return procs, totalThreads, nextTimes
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
