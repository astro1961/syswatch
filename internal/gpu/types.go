package gpu

// Stats holds real-time GPU telemetry across NVIDIA, AMD, and Intel adapters.
type Stats struct {
	Available bool
	Vendor    string  // "NVIDIA", "AMD", "Intel", or ""
	Name      string  // Short display name, e.g. "RTX 4070", "Intel iGPU"
	UtilPct   float64 // 0..100
	FreqMHz   int
	TempC     float64
	HasTemp   bool
	PowerW    float64
	HasPower  bool
	VRAMUsed  uint64
	VRAMTotal uint64
	HasVRAM   bool
}

// Collector retrieves current GPU telemetry.
type Collector interface {
	Collect() Stats
}
