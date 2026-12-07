package disk

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMergeContiguousExtents(t *testing.T) {
	in := []Extent{
		{Logical: 0, Physical: 1000, Length: 4096},
		{Logical: 4096, Physical: 5096, Length: 8192},  // physically contiguous!
		{Logical: 12288, Physical: 90000, Length: 4096}, // separate physical fragment
	}
	got := MergeContiguousExtents(in)
	if len(got) != 2 {
		t.Fatalf("expected 2 merged physical runs, got %d: %+v", len(got), got)
	}
	if got[0].Physical != 1000 || got[0].Length != 12288 {
		t.Fatalf("unexpected first merged extent: %+v", got[0])
	}
	if got[1].Physical != 90000 || got[1].Length != 4096 {
		t.Fatalf("unexpected second extent: %+v", got[1])
	}

	// btrfs zstd compressed extents (FIEMAP_EXTENT_ENCODED): on-disk delta <= logical 128 KiB
	btrfsExts := []Extent{
		{Logical: 0, Physical: 41126572032, Length: 131072, Flags: FiemapExtentEncoded},
		{Logical: 131072, Physical: 41126649856, Length: 131072, Flags: FiemapExtentEncoded}, // +77824 <= 131072 -> contiguous!
		{Logical: 262144, Physical: 41126727680, Length: 131072, Flags: FiemapExtentEncoded}, // +77824 <= 131072 -> contiguous!
		{Logical: 393216, Physical: 41270706176, Length: 131072, Flags: FiemapExtentEncoded}, // +143 MiB -> real fragment!
	}
	gotBtrfs := MergeContiguousExtents(btrfsExts)
	if len(gotBtrfs) != 2 {
		t.Fatalf("expected 2 runs for compressed btrfs extents, got %d: %+v", len(gotBtrfs), gotBtrfs)
	}
}

func TestLiveMapperRealFileAndZoom(t *testing.T) {
	// Use a temp dir inside home/repo or os.TempDir; on Linux tmpfs may not support FIEMAP,
	// so prefer a temp dir inside the current working directory (real disk FS).
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(wd, ".syswatch-disktest-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)

	p := filepath.Join(dir, "sample.bin")
	payload := bytes.Repeat([]byte("SYSWATCH"), 16*1024) // 128 KiB
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(payload); err != nil {
		f.Close()
		t.Fatal(err)
	}
	_ = f.Sync() // ensure extents are flushed so FIEMAP sees physical allocation
	f.Close()

	exts, err := GetFileExtents(p)
	if err != nil {
		if runtime.GOOS == "linux" {
			t.Fatalf("FIEMAP failed on real filesystem %s: %v", p, err)
		}
		t.Skipf("extents unavailable on %s: %v", runtime.GOOS, err)
	}
	if len(exts) == 0 {
		t.Fatalf("expected at least 1 physical extent for 128 KiB synced file")
	}

	vol := Volume{
		Device:     "/dev/test",
		MountPoint: "/",
		FSType:     "testfs",
		TotalBytes: 256 * 1024 * 1024 * 1024,
		UsedBytes:  128 * 1024 * 1024 * 1024,
		FreeBytes:  128 * 1024 * 1024 * 1024,
	}
	m := NewLiveMapper(vol, dir, 1024)
	if err := m.ScanFile(p, true); err != nil {
		t.Fatalf("ScanFile failed: %v", err)
	}
	snap := m.Snapshot()
	if snap.TotalFiles != 1 {
		t.Fatalf("expected TotalFiles=1, got %d", snap.TotalFiles)
	}
	if len(snap.Cells) != 1024 {
		t.Fatalf("expected 1024 cells, got %d", len(snap.Cells))
	}
	lit, live := 0, 0
	for _, c := range snap.Cells {
		if c.Occupancy > 0 {
			lit++
		}
		if c.Live {
			live++
		}
	}
	if lit == 0 || live == 0 {
		t.Fatalf("expected lit>0 and live>0 cells, got lit=%d live=%d", lit, live)
	}

	if z := m.ZoomIn(); z != 2 {
		t.Fatalf("expected zoom 2, got %d", z)
	}
	if z := m.ZoomOut(); z != 1 {
		t.Fatalf("expected zoom 1, got %d", z)
	}

	// Prime cache after zoom change, then verify UpdateVolumeStats with same TotalBytes does not mark dirty
	_ = m.Snapshot()
	vol2 := vol
	vol2.UsedBytes += 1024 * 1024
	m.UpdateVolumeStats(vol2)
	if m.dirty {
		t.Fatalf("expected dirty=false when only UsedBytes changed")
	}
	if m.Snapshot().Volume.UsedBytes != vol2.UsedBytes {
		t.Fatalf("expected updated UsedBytes=%d, got %d", vol2.UsedBytes, m.Snapshot().Volume.UsedBytes)
	}

	// Remove file and verify incremental cleanup
	_ = os.Remove(p)
	if err := m.ScanFile(p, false); err != nil {
		t.Fatalf("ScanFile on removed file failed: %v", err)
	}
	snap2 := m.Snapshot()
	if snap2.TotalFiles != 0 {
		t.Fatalf("expected TotalFiles=0 after removal, got %d", snap2.TotalFiles)
	}
}
