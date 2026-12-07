package disk

import "time"

const (
	// DefaultBlocks is the default 64x16 = 1024 fine mini-square matrix.
	DefaultBlocks = 1024
	// MaxTopFragmented is the number of worst-fragmented files tracked for F3 view.
	MaxTopFragmented = 24
)

// Volume describes a mounted filesystem/drive.
type Volume struct {
	Device     string
	MountPoint string
	FSType     string
	TotalBytes uint64
	UsedBytes  uint64
	FreeBytes  uint64
}

// Extent represents one physical contiguous byte range on storage.
type Extent struct {
	Logical  uint64
	Physical uint64
	Length   uint64
	Flags    uint32
}

// FileFragInfo tracks fragmentation metadata for a single file.
type FileFragInfo struct {
	Path      string
	SizeBytes uint64
	Fragments int
}

// CellSummary is the normalized rendering state for one disk map mini-square.
type CellSummary struct {
	Occupancy float64 // 0.0 .. 1.0 fill level
	FragRatio float64 // 0.0 .. 1.0 share of fragmented bytes in this cell
	Live      bool    // true if touched recently by fsnotify live write/create
}

// FragSnapshot is an immutable snapshot consumed by the TUI renderer.
type FragSnapshot struct {
	Volume             Volume
	ScanRoot           string
	TotalBlocks        int
	Zoom               int
	Cells              []CellSummary
	TotalFiles         int
	FragmentedFiles    int
	TotalFragments     int
	FragmentedPct      float64
	AvgExtentBytes     uint64
	LargestExtentBytes uint64
	TopFragmented      []FileFragInfo
	Scanning           bool
	Source             string // "FIEMAP LIVE", "NTFS LIVE", "STATFS"
	LastUpdated        time.Time
	Err                string
}

// IOStats holds system-wide disk throughput in MB/s.
type IOStats struct {
	ReadMBs  float64
	WriteMBs float64
}

// MergeContiguousExtents collapses physically adjacent extents (e.g. ext4/btrfs 128 MiB extent caps)
// into true physically contiguous runs.
func MergeContiguousExtents(exts []Extent) []Extent {
	if len(exts) <= 1 {
		return exts
	}
	merged := make([]Extent, 0, len(exts))
	cur := exts[0]
	for i := 1; i < len(exts); i++ {
		next := exts[i]
		if cur.Length > 0 && cur.Physical+cur.Length == next.Physical {
			cur.Length += next.Length
		} else {
			if cur.Length > 0 {
				merged = append(merged, cur)
			}
			cur = next
		}
	}
	if cur.Length > 0 {
		merged = append(merged, cur)
	}
	return merged
}
