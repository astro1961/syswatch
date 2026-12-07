//go:build linux

package sysinfo

import (
	"math"
	"testing"
)

func TestParseMemInfo(t *testing.T) {
	sample := `MemTotal:       16384000 kB
MemFree:         2000000 kB
MemAvailable:    6000000 kB
Buffers:          500000 kB
Cached:          3500000 kB
SReclaimable:     500000 kB
Shmem:            400000 kB
SwapTotal:       8192000 kB
SwapFree:        7000000 kB
`
	m, err := ParseMemInfo(sample)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m.Total != 16384000*1024 {
		t.Fatalf("total mismatch: %d", m.Total)
	}
	if m.Cache != 4500000*1024 {
		t.Fatalf("cache mismatch: %d", m.Cache)
	}
	if m.FileCache != 4100000*1024 {
		t.Fatalf("file cache mismatch: %d", m.FileCache)
	}
	if m.Used != (16384000-2000000-4500000)*1024 {
		t.Fatalf("used mismatch: %d", m.Used)
	}
	if m.InUse != m.Total-m.Available {
		t.Fatalf("in_use mismatch: got %d want %d (MemTotal - MemAvailable)", m.InUse, m.Total-m.Available)
	}
	if m.SwapUsed != 1192000*1024 {
		t.Fatalf("swap used mismatch: %d", m.SwapUsed)
	}
}

func TestParseBuddyInfoFrag(t *testing.T) {
	sample := `Node 0, zone      DMA      0 0 0 0 0 0 0 0 0 1 3
Node 0, zone   Normal   1000 500 100 50 10 0 0 0 0 0 0
`
	frag, ok := ParseBuddyInfoFrag(sample)
	if !ok {
		t.Fatal("expected buddyinfo parse ok")
	}
	if frag <= 0 || frag > 100 {
		t.Fatalf("invalid frag pct: %f", frag)
	}
}

func TestParseCPUStat(t *testing.T) {
	sample := `cpu  100 20 80 800 50 10 5 0 0 0
cpu0 50 10 40 400 25 5 2 0 0 0
cpu1 50 10 40 400 25 5 3 0 0 0
`
	busy, total, cores, err := ParseCPUStat(sample)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if cores != 2 {
		t.Fatalf("expected 2 cores, got %d", cores)
	}
	if total != 1065 {
		t.Fatalf("expected total 1065, got %d", total)
	}
	if busy != 215 {
		t.Fatalf("expected busy 215, got %d", busy)
	}
	if math.Abs(float64(busy)/float64(total)-215.0/1065.0) > 1e-6 {
		t.Fatal("ratio mismatch")
	}
}
