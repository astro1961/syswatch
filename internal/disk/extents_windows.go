//go:build windows

package disk

import (
	"encoding/binary"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	fsctlGetRetrievalPointers = 0x00090073
	retrievalHeaderSize       = 16
	retrievalExtentSize       = 16
	retrievalBatchExtents     = 128
	retrievalMaxBatches       = 64
)

var (
	kernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procGetDiskFreeSpaceW    = kernel32.NewProc("GetDiskFreeSpaceW")
	procGetLogicalDriveStrsW = kernel32.NewProc("GetLogicalDriveStringsW")
	procGetDriveTypeW        = kernel32.NewProc("GetDriveTypeW")

	pdhDLL                        = windows.NewLazySystemDLL("pdh.dll")
	procPdhOpenQueryW             = pdhDLL.NewProc("PdhOpenQueryW")
	procPdhAddEnglishCounterW     = pdhDLL.NewProc("PdhAddEnglishCounterW")
	procPdhCollectQueryData       = pdhDLL.NewProc("PdhCollectQueryData")
	procPdhGetFormattedCounterVal = pdhDLL.NewProc("PdhGetFormattedCounterValue")
	procPdhCloseQuery             = pdhDLL.NewProc("PdhCloseQuery")
)

// PlatformSourceName returns the UI badge label for Windows NTFS/ReFS extents.
func PlatformSourceName() string {
	return "NTFS LIVE"
}

// DefaultScanRoot returns the target volume mount point so the entire drive is mapped.
func DefaultScanRoot(vol Volume) string {
	if vol.MountPoint != "" {
		return vol.MountPoint
	}
	return `C:\`
}

func sameFilesystemFilter(_ Volume, root string) func(string) bool {
	vol := filepath.VolumeName(root)
	return func(path string) bool {
		if vol == "" {
			return true
		}
		return strings.EqualFold(filepath.VolumeName(path), vol)
	}
}

func getClusterSize(path string) uint64 {
	vol := filepath.VolumeName(path)
	if vol == "" {
		return 4096
	}
	rootPtr, err := windows.UTF16PtrFromString(vol + `\`)
	if err != nil {
		return 4096
	}
	var sectorsPerCluster, bytesPerSector, freeClusters, totalClusters uint32
	r1, _, _ := procGetDiskFreeSpaceW.Call(
		uintptr(unsafe.Pointer(rootPtr)),
		uintptr(unsafe.Pointer(&sectorsPerCluster)),
		uintptr(unsafe.Pointer(&bytesPerSector)),
		uintptr(unsafe.Pointer(&freeClusters)),
		uintptr(unsafe.Pointer(&totalClusters)),
	)
	if r1 == 0 || sectorsPerCluster == 0 || bytesPerSector == 0 {
		return 4096
	}
	return uint64(sectorsPerCluster) * uint64(bytesPerSector)
}

// GetFileExtents queries real NTFS/ReFS physical extents via FSCTL_GET_RETRIEVAL_POINTERS (read-only).
func GetFileExtents(path string) ([]Extent, error) {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(
		ptr,
		windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)

	clusterSize := getClusterSize(path)
	inBuf := make([]byte, 8)
	outBuf := make([]byte, retrievalHeaderSize+retrievalBatchExtents*retrievalExtentSize)

	var out []Extent
	var nextStartVcn int64

	for batch := 0; batch < retrievalMaxBatches; batch++ {
		binary.LittleEndian.PutUint64(inBuf, uint64(nextStartVcn))
		var bytesReturned uint32
		err := windows.DeviceIoControl(
			h,
			fsctlGetRetrievalPointers,
			&inBuf[0], uint32(len(inBuf)),
			&outBuf[0], uint32(len(outBuf)),
			&bytesReturned,
			nil,
		)
		moreData := errors.Is(err, windows.ERROR_MORE_DATA)
		if err != nil && !moreData {
			if errors.Is(err, windows.ERROR_HANDLE_EOF) {
				break
			}
			return nil, err
		}
		if bytesReturned < retrievalHeaderSize {
			break
		}

		extCount := int(binary.LittleEndian.Uint32(outBuf[0:4]))
		startVcn := int64(binary.LittleEndian.Uint64(outBuf[8:16]))
		maxFit := int(bytesReturned-retrievalHeaderSize) / retrievalExtentSize
		if extCount > maxFit {
			extCount = maxFit
		}

		curVcn := startVcn
		for i := 0; i < extCount; i++ {
			off := retrievalHeaderSize + i*retrievalExtentSize
			nextVcn := int64(binary.LittleEndian.Uint64(outBuf[off : off+8]))
			lcn := int64(binary.LittleEndian.Uint64(outBuf[off+8 : off+16]))
			if nextVcn > curVcn && lcn >= 0 {
				out = append(out, Extent{
					Logical:  uint64(curVcn) * clusterSize,
					Physical: uint64(lcn) * clusterSize,
					Length:   uint64(nextVcn-curVcn) * clusterSize,
				})
			}
			curVcn = nextVcn
		}
		nextStartVcn = curVcn
		if !moreData || extCount == 0 {
			break
		}
	}

	return MergeContiguousExtents(out), nil
}

// ListVolumes enumerates fixed and removable Windows drive letters.
func ListVolumes() ([]Volume, error) {
	buf := make([]uint16, 256)
	n, _, _ := procGetLogicalDriveStrsW.Call(uintptr(len(buf)-1), uintptr(unsafe.Pointer(&buf[0])))
	if n == 0 {
		return nil, errors.New("GetLogicalDriveStringsW failed")
	}

	var vols []Volume
	start := 0
	for i := 0; i < int(n); i++ {
		if buf[i] != 0 {
			continue
		}
		if i > start {
			root := syscall.UTF16ToString(buf[start:i])
			rootPtr, err := windows.UTF16PtrFromString(root)
			if err == nil {
				dt, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(rootPtr)))
				if dt == 3 || dt == 2 { // DRIVE_FIXED or DRIVE_REMOVABLE
					var freeAvail, totalBytes, totalFree uint64
					if err := windows.GetDiskFreeSpaceEx(rootPtr, &freeAvail, &totalBytes, &totalFree); err == nil && totalBytes > 0 {
						fsBuf := make([]uint16, 64)
						_ = windows.GetVolumeInformation(rootPtr, nil, 0, nil, nil, nil, &fsBuf[0], uint32(len(fsBuf)))
						fsName := syscall.UTF16ToString(fsBuf)
						if fsName == "" {
							fsName = "NTFS"
						}
						used := uint64(0)
						if totalBytes > totalFree {
							used = totalBytes - totalFree
						}
						vols = append(vols, Volume{
							Device:     strings.TrimRight(root, `\`),
							MountPoint: root,
							FSType:     fsName,
							TotalBytes: totalBytes,
							UsedBytes:  used,
							FreeBytes:  freeAvail,
						})
					}
				}
			}
		}
		start = i + 1
	}
	if len(vols) == 0 {
		return nil, errors.New("no Windows volumes found")
	}
	return vols, nil
}

func shouldSkipDir(path string) bool {
	lower := strings.ToLower(filepath.Clean(path))
	return strings.Contains(lower, `\windows\winsxs`) || strings.Contains(lower, `\$recycle.bin`) || strings.Contains(lower, `\system volume information`)
}

type pdhFmtCounterValue struct {
	CStatus     uint32
	_           uint32
	DoubleValue float64
}

// IOTracker reads Windows disk throughput via PDH PhysicalDisk(_Total) counters.
type IOTracker struct {
	mu           sync.Mutex
	query        uintptr
	readCounter  uintptr
	writeCounter uintptr
	ok           bool
}

func NewIOTracker() *IOTracker {
	t := &IOTracker{}
	if pdhDLL.Load() != nil {
		return t
	}
	var q uintptr
	r1, _, _ := procPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&q)))
	if r1 != 0 {
		return t
	}
	rPath, _ := windows.UTF16PtrFromString(`\PhysicalDisk(_Total)\Disk Read Bytes/sec`)
	wPath, _ := windows.UTF16PtrFromString(`\PhysicalDisk(_Total)\Disk Write Bytes/sec`)
	var rc, wc uintptr
	r2, _, _ := procPdhAddEnglishCounterW.Call(q, uintptr(unsafe.Pointer(rPath)), 0, uintptr(unsafe.Pointer(&rc)))
	r3, _, _ := procPdhAddEnglishCounterW.Call(q, uintptr(unsafe.Pointer(wPath)), 0, uintptr(unsafe.Pointer(&wc)))
	if r2 != 0 || r3 != 0 {
		_, _, _ = procPdhCloseQuery.Call(q)
		return t
	}
	_, _, _ = procPdhCollectQueryData.Call(q)
	t.query = q
	t.readCounter = rc
	t.writeCounter = wc
	t.ok = true
	return t
}

// Close releases the underlying Windows PDH query handle.
func (t *IOTracker) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ok && t.query != 0 {
		_, _, _ = procPdhCloseQuery.Call(t.query)
		t.query = 0
		t.readCounter = 0
		t.writeCounter = 0
		t.ok = false
	}
	return nil
}

func (t *IOTracker) Sample() IOStats {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.ok {
		return IOStats{}
	}
	if r, _, _ := procPdhCollectQueryData.Call(t.query); r != 0 {
		return IOStats{}
	}
	const pdhFmtDouble = 0x00000200
	var rv, wv pdhFmtCounterValue
	_, _, _ = procPdhGetFormattedCounterVal.Call(t.readCounter, pdhFmtDouble, 0, uintptr(unsafe.Pointer(&rv)))
	_, _, _ = procPdhGetFormattedCounterVal.Call(t.writeCounter, pdhFmtDouble, 0, uintptr(unsafe.Pointer(&wv)))
	var out IOStats
	if rv.CStatus == 0 && rv.DoubleValue >= 0 {
		out.ReadMBs = rv.DoubleValue / (1024.0 * 1024.0)
	}
	if wv.CStatus == 0 && wv.DoubleValue >= 0 {
		out.WriteMBs = wv.DoubleValue / (1024.0 * 1024.0)
	}
	return out
}
