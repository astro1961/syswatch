//go:build linux

package disk

import (
	"bufio"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	fsIocFiemap           = 0xC020660B
	fiemapExtentLast      = 0x00000001
	fiemapExtentUnknown   = 0x00000002
	fiemapExtentInline    = 0x00000200
	fiemapHeaderSize      = 32
	fiemapExtentSize      = 56
	fiemapBatchExtents    = 128
	fiemapMaxBatchesPerFd = 64
)

// PlatformSourceName returns the UI badge label for this OS.
func PlatformSourceName() string {
	return "FIEMAP LIVE"
}

// DefaultScanRoot returns the target volume mount point so the entire filesystem is mapped.
func DefaultScanRoot(vol Volume) string {
	if vol.MountPoint != "" {
		return vol.MountPoint
	}
	return "/"
}

// sameFilesystemFilter returns a predicate matching ALL mount points backed by the same
// physical block device as vol (crucial for btrfs where subvolumes like /@home and /@log
// get distinct st_dev IDs on the same underlying /dev/mapper/root volume).
func sameFilesystemFilter(vol Volume, root string) func(string) bool {
	allowed := make(map[uint64]bool, 8)
	var rootSt unix.Stat_t
	if err := unix.Lstat(root, &rootSt); err == nil {
		allowed[uint64(rootSt.Dev)] = true
	}
	if vol.Device != "" {
		if f, err := os.Open("/proc/mounts"); err == nil {
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				fields := strings.Fields(sc.Text())
				if len(fields) < 2 {
					continue
				}
				if fields[0] == vol.Device {
					mp := unescapeMountPath(fields[1])
					var st unix.Stat_t
					if err := unix.Lstat(mp, &st); err == nil {
						allowed[uint64(st.Dev)] = true
					}
				}
			}
			f.Close()
		}
	}
	if len(allowed) == 0 {
		return func(string) bool { return true }
	}
	return func(path string) bool {
		var st unix.Stat_t
		if err := unix.Lstat(path, &st); err != nil {
			return false
		}
		return allowed[uint64(st.Dev)]
	}
}

// GetFileExtents queries physical disk extents for a file using Linux FS_IOC_FIEMAP (read-only).
func GetFileExtents(path string) ([]Extent, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)

	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	if (st.Mode & unix.S_IFMT) != unix.S_IFREG {
		return nil, nil
	}
	if st.Size <= 0 {
		return nil, nil
	}

	buf := make([]byte, fiemapHeaderSize+fiemapBatchExtents*fiemapExtentSize)
	var out []Extent
	var start uint64

	for batch := 0; batch < fiemapMaxBatchesPerFd; batch++ {
		clear(buf[:fiemapHeaderSize])
		binary.LittleEndian.PutUint64(buf[0:8], start)
		binary.LittleEndian.PutUint64(buf[8:16], math.MaxUint64-start)
		binary.LittleEndian.PutUint32(buf[16:20], 0) // fm_flags (no SYNC to stay 100% read-only)
		binary.LittleEndian.PutUint32(buf[24:28], fiemapBatchExtents)

		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(fsIocFiemap), uintptr(unsafe.Pointer(&buf[0])))
		if errno != 0 {
			return nil, errno
		}

		mapped := int(binary.LittleEndian.Uint32(buf[20:24]))
		if mapped == 0 {
			break
		}
		if mapped > fiemapBatchExtents {
			mapped = fiemapBatchExtents
		}

		lastSeen := false
		for i := 0; i < mapped; i++ {
			off := fiemapHeaderSize + i*fiemapExtentSize
			logical := binary.LittleEndian.Uint64(buf[off : off+8])
			physical := binary.LittleEndian.Uint64(buf[off+8 : off+16])
			length := binary.LittleEndian.Uint64(buf[off+16 : off+24])
			flags := binary.LittleEndian.Uint32(buf[off+40 : off+44])

			if flags&fiemapExtentLast != 0 {
				lastSeen = true
			}
			// Skip inline metadata or unknown physical extents that have no LBA
			if length > 0 && (flags&(fiemapExtentUnknown|fiemapExtentInline) == 0) {
				out = append(out, Extent{
					Logical:  logical,
					Physical: physical,
					Length:   length,
					Flags:    flags,
				})
			}
			nextStart := logical + length
			if nextStart > start {
				start = nextStart
			}
		}

		if lastSeen || mapped < fiemapBatchExtents {
			break
		}
	}

	return MergeContiguousExtents(out), nil
}

// ListVolumes returns real mounted block filesystems from /proc/mounts.
func ListVolumes() ([]Volume, error) {
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return nil, err
	}
	defer f.Close()

	skipFS := map[string]bool{
		"proc": true, "sysfs": true, "devtmpfs": true, "devpts": true,
		"tmpfs": true, "cgroup": true, "cgroup2": true, "pstore": true,
		"efivarfs": true, "bpf": true, "tracefs": true, "debugfs": true,
		"securityfs": true, "hugetlbfs": true, "mqueue": true, "fusectl": true,
		"configfs": true, "overlay": true, "squashfs": true, "autofs": true,
		"rpc_pipefs": true, "nsfs": true, "ramfs": true,
	}

	seenDev := make(map[string]bool)
	var vols []Volume
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 {
			continue
		}
		dev, mount, fstype := fields[0], unescapeMountPath(fields[1]), fields[2]
		if skipFS[fstype] || !strings.HasPrefix(dev, "/dev/") {
			continue
		}
		if strings.HasPrefix(dev, "/dev/loop") {
			continue
		}
		// Keep shortest mount point per block device (e.g. "/" over btrfs subvolume bind mounts)
		if seenDev[dev] && mount != "/" {
			continue
		}
		var sf unix.Statfs_t
		if err := unix.Statfs(mount, &sf); err != nil {
			continue
		}
		total := sf.Blocks * uint64(sf.Bsize)
		if total == 0 {
			continue
		}
		free := sf.Bavail * uint64(sf.Bsize)
		used := uint64(0)
		if sf.Blocks > sf.Bfree {
			used = (sf.Blocks - sf.Bfree) * uint64(sf.Bsize)
		}
		v := Volume{
			Device:     dev,
			MountPoint: mount,
			FSType:     fstype,
			TotalBytes: total,
			UsedBytes:  used,
			FreeBytes:  free,
		}
		if mount == "/" && seenDev[dev] {
			// Replace earlier subvolume entry with root "/"
			for i := range vols {
				if vols[i].Device == dev {
					vols[i] = v
					break
				}
			}
			continue
		}
		seenDev[dev] = true
		vols = append(vols, v)
	}

	// Put "/" first so it is the default volume
	for i := range vols {
		if vols[i].MountPoint == "/" && i != 0 {
			vols[0], vols[i] = vols[i], vols[0]
			break
		}
	}
	if len(vols) == 0 {
		return nil, errors.New("no block filesystems found")
	}
	return vols, nil
}

func unescapeMountPath(s string) string {
	s = strings.ReplaceAll(s, `\040`, " ")
	s = strings.ReplaceAll(s, `\011`, "\t")
	return s
}

func shouldSkipDir(path string) bool {
	clean := filepath.Clean(path)
	switch clean {
	case "/proc", "/sys", "/dev", "/run", "/tmp", "/var/run", "/lost+found":
		return true
	}
	return false
}

// IOTracker computes real-time read/write MB/s from /proc/diskstats.
type IOTracker struct {
	mu           sync.Mutex
	prevReadSec  uint64
	prevWriteSec uint64
	prevAt       time.Time
	initialized  bool
}

func NewIOTracker() *IOTracker {
	return &IOTracker{}
}

// Close releases any platform resources held by the I/O tracker.
func (t *IOTracker) Close() error {
	return nil
}

var (
	wholeDiskNVMe = regexp.MustCompile(`^nvme\d+n\d+$`)
	wholeDiskSD   = regexp.MustCompile(`^(?:sd|vd|hd|xvd)[a-z]+$`)
	wholeDiskMMC  = regexp.MustCompile(`^mmcblk\d+$`)
)

func isWholeBlockDevice(name string) bool {
	return wholeDiskNVMe.MatchString(name) || wholeDiskSD.MatchString(name) || wholeDiskMMC.MatchString(name)
}

func (t *IOTracker) Sample() IOStats {
	f, err := os.Open("/proc/diskstats")
	if err != nil {
		return IOStats{}
	}
	defer f.Close()

	var readSec, writeSec uint64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 10 {
			continue
		}
		if !isWholeBlockDevice(fields[2]) {
			continue
		}
		r, _ := strconv.ParseUint(fields[5], 10, 64)
		w, _ := strconv.ParseUint(fields[9], 10, 64)
		readSec += r
		writeSec += w
	}

	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.initialized {
		t.prevReadSec = readSec
		t.prevWriteSec = writeSec
		t.prevAt = now
		t.initialized = true
		return IOStats{}
	}
	dt := now.Sub(t.prevAt).Seconds()
	var out IOStats
	if dt > 0.05 {
		if readSec >= t.prevReadSec {
			out.ReadMBs = float64(readSec-t.prevReadSec) * 512.0 / (1024.0 * 1024.0) / dt
		}
		if writeSec >= t.prevWriteSec {
			out.WriteMBs = float64(writeSec-t.prevWriteSec) * 512.0 / (1024.0 * 1024.0) / dt
		}
	}
	t.prevReadSec = readSec
	t.prevWriteSec = writeSec
	t.prevAt = now
	return out
}
