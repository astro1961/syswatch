package gpu

// Stats holds real-time GPU telemetry across NVIDIA, AMD, and Intel adapters.
type Stats struct {
	Available  bool
	Vendor     string  // "NVIDIA", "AMD", "Intel", or ""
	Name       string  // Short display name, e.g. "RTX 4070", "Intel iGPU"
	UtilPct    float64 // 0..100 engine utilization (valid only when HasUtil is true)
	HasUtil    bool    // True when genuine hardware engine busy% is available
	UtilLabel  string  // Optional label qualifier, e.g. "Render" for Intel i915 rcs0-busy
	GTAwakePct float64 // Optional Intel RC6 active (non-sleep) percentage
	HasGTAwake bool    // True when RC6 residency delta is available
	FreqMHz    int
	TempC      float64
	HasTemp    bool
	PowerW     float64
	HasPower   bool
	VRAMUsed   uint64
	VRAMTotal  uint64
	HasVRAM    bool
}

// Collector retrieves current GPU telemetry and releases OS resources on Close.
type Collector interface {
	Collect() Stats
	Close() error
}
