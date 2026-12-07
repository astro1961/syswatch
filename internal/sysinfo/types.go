package sysinfo

import "time"

// MemStats represents system RAM and swap usage, following accurate Linux/Windows semantics.
type MemStats struct {
	Total      uint64  // Total physical RAM in bytes
	Free       uint64  // Completely unused RAM in bytes
	Cache      uint64  // Total cache (Buffers + Cached + SReclaimable on Linux; SystemCache on Windows)
	Shmem      uint64  // Shared memory / tmpfs (cannot be dropped like file cache)
	FileCache  uint64  // Reclaimable file cache (Cache - Shmem)
	Used       uint64  // Process-held RAM (Total - Free - Cache)
	InUse      uint64  // Non-reclaimable RAM (Used + Shmem)
	Available  uint64  // MemAvailable / PhysicalAvailable
	SwapTotal  uint64  // Total swap / pagefile in bytes
	SwapUsed   uint64  // Used swap / pagefile in bytes
	FragPct    float64 // Physical RAM fragmentation index (0..100, Linux /proc/buddyinfo)
	HasFragPct bool    // True when physical RAM fragmentation telemetry is available
}

// CPUStats represents aggregate CPU utilization, clock, temperature, load, and uptime.
type CPUStats struct {
	UsagePct   float64   // Total CPU usage (0..100 across all cores)
	PerCorePct []float64 // Per-logical-core usage (0..100) when available
	BusyCore   float64   // Equivalent busy cores (e.g. 2.3 = 230% top-style)
	Cores      int
	FreqGHz    float64
	TempC      float64
	HasTemp    bool
	Load1      float64
	Load5      float64
	Load15     float64
	HasLoad    bool
	Uptime     time.Duration
}

// HostInfo captures static system identity displayed in the top bar.
type HostInfo struct {
	OS       string // e.g. "Linux 6.14" or "Windows 11"
	CPUModel string // Compact CPU name, e.g. "i7-13700K"
}

// ProcessInfo represents one live OS process (read-only telemetry).
type ProcessInfo struct {
	PID         int
	Name        string // Short process name (comm / exe basename without .exe)
	Args        string // Full command line when readable
	CWD         string // Working directory when readable
	ContainerID string // Docker container ID if running inside a container
	MemBytes    uint64 // Resident set size (VmRSS / WorkingSetSize)
	CPUPct      float64
	Threads     int
}

// Snapshot is a single read-only point-in-time reading of host telemetry.
type Snapshot struct {
	Timestamp    time.Time
	Host         HostInfo
	Mem          MemStats
	CPU          CPUStats
	Processes    []ProcessInfo
	TotalProcs   int
	TotalThreads int
}

// Collector gathers OS telemetry snapshots.
type Collector interface {
	Collect() (Snapshot, error)
}
