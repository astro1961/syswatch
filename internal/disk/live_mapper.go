package disk

import (
	"container/heap"
	"context"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

const (
	maxScanFiles   = 80000
	maxWatchDirs   = 200
	liveFlashTTL   = 2500 * time.Millisecond
	scanWorkers    = 2
	minTrackSize   = 4096      // minimum for single-file live fsnotify updates
	bfsMinFileSize = 64 * 1024 // bulk volume scan prioritizes files >= 64 KiB (>96% of disk bytes, low CPU)
	rebuildMinStep = 1000 * time.Millisecond
)

type fileEntry struct {
	size      uint64
	extents   []Extent
	fragments int
	liveUntil time.Time
}

// LiveMapper maintains a real-time physical disk fragmentation map for a Volume + ScanRoot.
// It is strictly read-only: it only opens files O_RDONLY for FIEMAP/RETRIEVAL_POINTERS
// and watches directory events with fsnotify.
type LiveMapper struct {
	mu          sync.RWMutex
	vol         Volume
	scanRoot    string
	totalBlocks int
	zoom        int
	zoomWindow  int // 0 .. zoom-1

	files        map[string]*fileEntry
	scanning     bool
	dirty        bool
	lastUpdated  time.Time
	lastRebuild  time.Time
	lastErr      string
	cachedSnap   FragSnapshot
	hasLiveFlash bool

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewLiveMapper creates a read-only live fragmentation mapper.
func NewLiveMapper(vol Volume, scanRoot string, totalBlocks int) *LiveMapper {
	if totalBlocks <= 0 {
		totalBlocks = DefaultBlocks
	}
	if scanRoot == "" {
		scanRoot = DefaultScanRoot(vol)
	}
	return &LiveMapper{
		vol:         vol,
		scanRoot:    scanRoot,
		totalBlocks: totalBlocks,
		zoom:        1,
		files:       make(map[string]*fileEntry, 4096),
		dirty:       true,
	}
}

// Start begins asynchronous initial scanning and fsnotify live tracking.
func (m *LiveMapper) Start(parent context.Context) {
	m.Stop()
	ctx, cancel := context.WithCancel(parent)
	m.mu.Lock()
	m.cancel = cancel
	m.scanning = true
	m.dirty = true
	vol := m.vol
	root := m.scanRoot
	m.mu.Unlock()

	m.wg.Add(2)
	go func() {
		defer m.wg.Done()
		m.runInitialScan(ctx, vol, root)
	}()
	go func() {
		defer m.wg.Done()
		m.runLiveWatcher(ctx, root)
	}()
}

// Stop cancels background scanning and closes fsnotify watchers.
func (m *LiveMapper) Stop() {
	m.mu.Lock()
	cancel := m.cancel
	m.cancel = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.wg.Wait()
}

// SwitchVolume resets the mapper to a new volume and scan root and restarts scanning.
func (m *LiveMapper) SwitchVolume(parent context.Context, vol Volume, scanRoot string) {
	m.Stop()
	if scanRoot == "" {
		scanRoot = DefaultScanRoot(vol)
	}
	m.mu.Lock()
	m.vol = vol
	m.scanRoot = scanRoot
	m.zoom = 1
	m.zoomWindow = 0
	m.files = make(map[string]*fileEntry, 4096)
	m.dirty = true
	m.lastErr = ""
	m.mu.Unlock()
	m.Start(parent)
}

// SetZoom sets zoom factor (1, 2, 4, or 8).
func (m *LiveMapper) SetZoom(z int) {
	switch z {
	case 1, 2, 4, 8:
	default:
		if z < 1 {
			z = 1
		} else {
			z = 8
		}
	}
	m.mu.Lock()
	m.zoom = z
	if m.zoomWindow >= z {
		m.zoomWindow = 0
	}
	m.dirty = true
	m.mu.Unlock()
}

// ZoomIn doubles zoom up to 8x.
func (m *LiveMapper) ZoomIn() int {
	m.mu.Lock()
	if m.zoom < 8 {
		m.zoom *= 2
		m.dirty = true
	}
	z := m.zoom
	m.mu.Unlock()
	return z
}

// ZoomOut halves zoom down to 1x.
func (m *LiveMapper) ZoomOut() int {
	m.mu.Lock()
	if m.zoom > 1 {
		m.zoom /= 2
		if m.zoomWindow >= m.zoom {
			m.zoomWindow = 0
		}
		m.dirty = true
	}
	z := m.zoom
	m.mu.Unlock()
	return z
}

// UpdateVolumeStats updates used/free space metrics without invalidating the physical extent cache.
// Only a change in TotalBytes triggers a map rebuild (since bucket span depends on volume capacity).
func (m *LiveMapper) UpdateVolumeStats(vol Volume) {
	m.mu.Lock()
	if m.vol.MountPoint == vol.MountPoint {
		if m.vol != vol {
			totalChanged := m.vol.TotalBytes != vol.TotalBytes
			m.vol = vol
			m.cachedSnap.Volume = vol
			if totalChanged {
				m.dirty = true
			}
		}
	}
	m.mu.Unlock()
}

// ScanFile inspects a single file synchronously (useful for tests and live watcher updates).
func (m *LiveMapper) ScanFile(path string, markLive bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			m.removeFile(path)
			return nil
		}
		return err
	}
	if !info.Mode().IsRegular() || info.Size() < minTrackSize {
		m.removeFile(path)
		return nil
	}

	exts, err := GetFileExtents(path)
	if err != nil {
		return err
	}
	if len(exts) == 0 {
		m.removeFile(path)
		return nil
	}

	entry := &fileEntry{
		size:      uint64(info.Size()),
		extents:   exts,
		fragments: len(exts),
	}
	if markLive {
		entry.liveUntil = time.Now().Add(liveFlashTTL)
	}

	m.mu.Lock()
	m.files[path] = entry
	m.dirty = true
	m.lastUpdated = time.Now()
	if markLive {
		m.hasLiveFlash = true
	}
	m.mu.Unlock()
	return nil
}

func (m *LiveMapper) removeFile(path string) {
	m.mu.Lock()
	if _, ok := m.files[path]; ok {
		delete(m.files, path)
		m.dirty = true
		m.lastUpdated = time.Now()
	}
	m.mu.Unlock()
}

// runInitialScan performs a same-filesystem Breadth-First Search (BFS) across the volume
// so all top-level regions (/usr, /var, /home, /opt, etc.) are sampled evenly rather than
// getting trapped in a single deep directory of tiny files.
func (m *LiveMapper) runInitialScan(ctx context.Context, vol Volume, root string) {
	defer func() {
		m.mu.Lock()
		m.scanning = false
		m.dirty = true
		m.mu.Unlock()
	}()

	sameFS := sameFilesystemFilter(vol, root)

	pathsCh := make(chan string, 1024)
	var workers sync.WaitGroup
	for i := 0; i < scanWorkers; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for p := range pathsCh {
				select {
				case <-ctx.Done():
					return
				default:
				}
				_ = m.ScanFile(p, false)
			}
		}()
	}

	queue := []string{root}
	count := 0

	for len(queue) > 0 && count < maxScanFiles {
		select {
		case <-ctx.Done():
			close(pathsCh)
			workers.Wait()
			return
		default:
		}

		cur := queue[0]
		queue = queue[1:]

		entries, err := os.ReadDir(cur)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if count >= maxScanFiles {
				break
			}
			typ := e.Type()
			if typ&os.ModeSymlink != 0 {
				continue
			}
			full := filepath.Join(cur, e.Name())
			if e.IsDir() {
				if shouldSkipDir(full) || !sameFS(full) {
					continue
				}
				queue = append(queue, full)
				continue
			}
			if !typ.IsRegular() {
				continue
			}
			// Bulk BFS prioritizes files >= 32 KiB so millions of tiny cache/metadata files don't starve full-disk coverage
			if info, err := e.Info(); err == nil && info.Size() < bfsMinFileSize {
				continue
			}
			count++
			select {
			case pathsCh <- full:
			case <-ctx.Done():
				close(pathsCh)
				workers.Wait()
				return
			}
		}
	}

	close(pathsCh)
	workers.Wait()
}

func (m *LiveMapper) runLiveWatcher(ctx context.Context, root string) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return
	}
	defer watcher.Close()

	// Prefer watching user's home directory when root is "/" so live writes flash immediately
	watchRoot := root
	if root == "/" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			watchRoot = home
		}
	}

	watched := 0
	addDir := func(dir string) {
		if watched >= maxWatchDirs || shouldSkipDir(dir) {
			return
		}
		if err := watcher.Add(dir); err == nil {
			watched++
		}
	}
	addDir(watchRoot)
	if entries, err := os.ReadDir(watchRoot); err == nil {
		for _, e := range entries {
			if watched >= maxWatchDirs {
				break
			}
			if e.IsDir() && e.Type()&os.ModeSymlink == 0 {
				sub := filepath.Join(watchRoot, e.Name())
				addDir(sub)
				if subEntries, err := os.ReadDir(sub); err == nil {
					for _, se := range subEntries {
						if watched >= maxWatchDirs {
							break
						}
						if se.IsDir() && se.Type()&os.ModeSymlink == 0 {
							addDir(filepath.Join(sub, se.Name()))
						}
					}
				}
			}
		}
	}

	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-watcher.Events:
			if !ok {
				return
			}
			if ev.Has(fsnotify.Remove) || ev.Has(fsnotify.Rename) {
				m.removeFile(ev.Name)
				continue
			}
			if ev.Has(fsnotify.Write) || ev.Has(fsnotify.Create) {
				if info, err := os.Lstat(ev.Name); err == nil {
					if info.IsDir() {
						addDir(ev.Name)
						continue
					}
					if info.Mode().IsRegular() {
						_ = m.ScanFile(ev.Name, true)
					}
				}
			}
		case _, ok := <-watcher.Errors:
			if !ok {
				return
			}
		}
	}
}

// Snapshot returns a thread-safe normalized FragSnapshot ready for rendering.
func (m *LiveMapper) Snapshot() FragSnapshot {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.dirty && !m.hasLiveFlash && len(m.cachedSnap.Cells) == m.totalBlocks {
		return m.cachedSnap
	}
	if !m.dirty && m.hasLiveFlash && now.Sub(m.lastRebuild) < rebuildMinStep {
		return m.cachedSnap
	}
	if m.scanning && len(m.cachedSnap.Cells) == m.totalBlocks && now.Sub(m.lastRebuild) < rebuildMinStep {
		return m.cachedSnap
	}

	snap := m.rebuildLocked(now)
	m.cachedSnap = snap
	m.dirty = false
	m.lastRebuild = now
	return snap
}

// fileFragSeverity computes a proportional fragmentation score [0..1] for a file so
// a huge multi-GB file split into 2 extents doesn't paint gigabytes bright coral,
// while genuinely fragmented files (many short extents) highlight clearly.
func fileFragSeverity(size uint64, fragments int) float64 {
	if fragments <= 1 {
		return 0.0
	}
	// Expected healthy chunk scale: 1 extent per 8 MiB (at least 3 extents before severe)
	scale := math.Max(3.0, float64(size)/(8.0*1024.0*1024.0))
	s := float64(fragments-1) / scale
	if s < 0.25 {
		return 0.25
	}
	if s > 1.0 {
		return 1.0
	}
	return s
}

func (m *LiveMapper) rebuildLocked(now time.Time) FragSnapshot {
	n := m.totalBlocks
	cells := make([]CellSummary, n)

	snap := FragSnapshot{
		Volume:      m.vol,
		ScanRoot:    m.scanRoot,
		TotalBlocks: n,
		Zoom:        m.zoom,
		Cells:       cells,
		Scanning:    m.scanning,
		Source:      PlatformSourceName(),
		LastUpdated: m.lastUpdated,
		Err:         m.lastErr,
	}

	if len(m.files) == 0 {
		m.hasLiveFlash = false
		return snap
	}

	minPhys := ^uint64(0)
	maxPhys := uint64(0)
	var totalBytes uint64
	var weightedFragBytes float64
	var totalExtents int
	var largestExtent uint64
	var fragFiles int
	anyLive := false

	topHeap := make(fragMinHeap, 0, MaxTopFragmented)

	for path, fe := range m.files {
		snap.TotalFiles++
		fWeight := fileFragSeverity(fe.size, fe.fragments)
		if fe.fragments > 1 {
			fragFiles++
			snap.TotalFragments += fe.fragments - 1
			item := FileFragInfo{
				Path:      path,
				SizeBytes: fe.size,
				Fragments: fe.fragments,
			}
			if len(topHeap) < MaxTopFragmented {
				heap.Push(&topHeap, item)
			} else if fragBetter(item, topHeap[0]) {
				topHeap[0] = item
				heap.Fix(&topHeap, 0)
			}
		}
		if now.Before(fe.liveUntil) {
			anyLive = true
		}
		for _, ext := range fe.extents {
			if ext.Length == 0 {
				continue
			}
			totalExtents++
			totalBytes += ext.Length
			if fWeight > 0 {
				weightedFragBytes += float64(ext.Length) * fWeight
			}
			if ext.Length > largestExtent {
				largestExtent = ext.Length
			}
			if ext.Physical < minPhys {
				minPhys = ext.Physical
			}
			end := ext.Physical + ext.Length
			if end > maxPhys {
				maxPhys = end
			}
		}
	}
	m.hasLiveFlash = anyLive
	snap.ScannedBytes = totalBytes

	if maxPhys <= minPhys {
		return snap
	}

	spanStart := uint64(0)
	spanEnd := maxPhys
	if m.vol.TotalBytes > spanEnd && minPhys < m.vol.TotalBytes {
		spanEnd = m.vol.TotalBytes
	} else if minPhys > m.vol.TotalBytes && m.vol.TotalBytes > 0 {
		spanStart = minPhys
	}
	fullSpan := spanEnd - spanStart
	if fullSpan == 0 {
		fullSpan = 1
	}

	zoom := m.zoom
	if zoom < 1 {
		zoom = 1
	}
	winSpan := fullSpan / uint64(zoom)
	if winSpan == 0 {
		winSpan = 1
	}
	winStart := spanStart + uint64(m.zoomWindow)*winSpan
	winEnd := winStart + winSpan

	occBytes := make([]uint64, n)
	fragWeighted := make([]float64, n)
	liveFlags := make([]bool, n)

	for _, fe := range m.files {
		fWeight := fileFragSeverity(fe.size, fe.fragments)
		isLive := now.Before(fe.liveUntil)
		for _, ext := range fe.extents {
			if ext.Length == 0 {
				continue
			}
			eStart := ext.Physical
			eEnd := ext.Physical + ext.Length
			if eEnd <= winStart || eStart >= winEnd {
				continue
			}
			if eStart < winStart {
				eStart = winStart
			}
			if eEnd > winEnd {
				eEnd = winEnd
			}
			iStart := int(float64(eStart-winStart) / float64(winSpan) * float64(n))
			iEnd := int(float64(eEnd-winStart-1) / float64(winSpan) * float64(n))
			if iStart < 0 {
				iStart = 0
			}
			if iEnd >= n {
				iEnd = n - 1
			}
			if iStart > iEnd {
				iStart = iEnd
			}
			spanCells := uint64(iEnd - iStart + 1)
			perCell := (eEnd - eStart) / spanCells
			if perCell == 0 {
				perCell = 1
			}
			for idx := iStart; idx <= iEnd; idx++ {
				occBytes[idx] += perCell
				if fWeight > 0 {
					fragWeighted[idx] += float64(perCell) * fWeight
				}
				if isLive {
					liveFlags[idx] = true
				}
			}
		}
	}

	// Normalize cell occupancy against bucket capacity and 85th-percentile non-empty density
	nonEmpty := make([]uint64, 0, n)
	for _, b := range occBytes {
		if b > 0 {
			nonEmpty = append(nonEmpty, b)
		}
	}
	refCap := winSpan / uint64(n)
	if refCap == 0 {
		refCap = 1
	}
	if len(nonEmpty) > 0 {
		sort.Slice(nonEmpty, func(i, j int) bool { return nonEmpty[i] < nonEmpty[j] })
		p85 := nonEmpty[int(float64(len(nonEmpty)-1)*0.85)]
		if p85 > 0 && p85 < refCap {
			refCap = p85
		}
	}

	for i := 0; i < n; i++ {
		if occBytes[i] == 0 {
			cells[i].Live = liveFlags[i]
			continue
		}
		occ := float64(occBytes[i]) / float64(refCap)
		if occ > 1.0 {
			occ = 1.0
		}
		if occ < 0.25 {
			occ = 0.25
		}
		fr := fragWeighted[i] / float64(occBytes[i])
		if fr > 1.0 {
			fr = 1.0
		}
		cells[i] = CellSummary{
			Occupancy: occ,
			FragRatio: fr,
			Live:      liveFlags[i],
		}
	}

	top := make([]FileFragInfo, len(topHeap))
	for i := len(top) - 1; i >= 0; i-- {
		top[i] = heap.Pop(&topHeap).(FileFragInfo)
	}

	snap.FragmentedFiles = fragFiles
	if totalBytes > 0 {
		snap.FragmentedPct = weightedFragBytes / float64(totalBytes) * 100.0
	}
	if totalExtents > 0 {
		snap.AvgExtentBytes = totalBytes / uint64(totalExtents)
	}
	snap.LargestExtentBytes = largestExtent
	snap.TopFragmented = top
	return snap
}

// fragBetter reports whether a ranks above b in the Top Fragmented Files table.
func fragBetter(a, b FileFragInfo) bool {
	if a.Fragments != b.Fragments {
		return a.Fragments > b.Fragments
	}
	return a.SizeBytes > b.SizeBytes
}

// fragMinHeap keeps the worst element at index 0 so tracking top-K files runs in O(F log K).
type fragMinHeap []FileFragInfo

func (h fragMinHeap) Len() int           { return len(h) }
func (h fragMinHeap) Less(i, j int) bool { return fragBetter(h[j], h[i]) } // min-heap by rank
func (h fragMinHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *fragMinHeap) Push(x any)        { *h = append(*h, x.(FileFragInfo)) }
func (h *fragMinHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
}
