package disk

import "time"

const (
	// DefaultBlocks is the high-resolution internal bucket count (4096) so wide/tall terminals
	// scale up smoothly with true physical precision instead of coarse upsampling.
	DefaultBlocks = 4096
	// MaxTopFragmented is the number of worst-fragmented files tracked for F3 view.
	MaxTopFragmented = 24
	// FiemapExtentEncoded marks compressed/encoded extents (e.g. btrfs zstd/lzo)
	// where logical Length >= actual compressed physical span.
	FiemapExtentEncoded uint32 = 0x0008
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
	ScannedBytes       uint64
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

// MergeContiguousExtents collapses physically adjacent extents into true physically contiguous runs.
// Handles both uncompressed extents (exact adjacency: prev.Physical + prev.Length == next.Physical)
// and compressed/encoded extents (btrfs/f2fs FIEMAP_EXTENT_ENCODED, where on-disk compressed length <= logical Length).
func MergeContiguousExtents(exts []Extent) []Extent {
	if len(exts) <= 1 {
		return exts
	}
	merged := make([]Extent, 0, len(exts))
	cur := exts[0]
	lastPhys := cur.Physical
	lastLen := cur.Length
	lastFlags := cur.Flags

	for i := 1; i < len(exts); i++ {
		next := exts[i]
		if next.Length == 0 {
			continue
		}
		exactAdjacent := lastLen > 0 && lastPhys+lastLen == next.Physical
		encodedStride := lastLen
		if encodedStride < 256*1024 {
			encodedStride = 256 * 1024
		}
		encodedAdjacent := (lastFlags&FiemapExtentEncoded != 0) &&
			next.Physical > lastPhys &&
			next.Physical <= lastPhys+encodedStride

		if exactAdjacent || encodedAdjacent {
			newEnd := next.Physical + next.Length
			if newEnd > cur.Physical {
				cur.Length = newEnd - cur.Physical
			}
			lastPhys = next.Physical
			lastLen = next.Length
			lastFlags = next.Flags
		} else {
			if cur.Length > 0 {
				merged = append(merged, cur)
			}
			cur = next
			lastPhys = next.Physical
			lastLen = next.Length
			lastFlags = next.Flags
		}
	}
	if cur.Length > 0 {
		merged = append(merged, cur)
	}
	return merged
}
