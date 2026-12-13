package ui

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/astro1961/syswatch/internal/disk"
	"github.com/astro1961/syswatch/internal/gpu"
	"github.com/astro1961/syswatch/internal/grouping"
	"github.com/astro1961/syswatch/internal/sysinfo"
)

// AppVersion is the semantic version string; overrideable via -ldflags at release build time.
var AppVersion = "v0.1.0"

const (
	historySize = 180
)

// Config configures the syswatch Bubble Tea TUI model.
type Config struct {
	Interval  time.Duration
	DiskDev   string
	ScanRoot  string
	RAMView   RAMViewMode
	GraphMode GraphMode
	Theme     Theme
	Demo      bool
	Width     int
	Height    int
}

type tickMsg time.Time
type animTickMsg time.Time

const animInterval = 160 * time.Millisecond

type sampleMsg struct {
	sys  sysinfo.Snapshot
	gpu  gpu.Stats
	disk disk.FragSnapshot
	io   disk.IOStats
	vols []disk.Volume
}

// Model implements tea.Model for the read-only SYSWATCH dashboard.
type Model struct {
	cfg    Config
	ctx    context.Context
	cancel context.CancelFunc

	sysCol      sysinfo.Collector
	gpuCol      gpu.Collector
	ioTracker   *disk.IOTracker
	mapper      *disk.LiveMapper
	dockerCache *sysinfo.DockerCache
	demoGen     *DemoGenerator
	pinner      *grouping.ColorPinner

	width  int
	height int

	sysSnap  sysinfo.Snapshot
	gpuStats gpu.Stats
	diskSnap disk.FragSnapshot
	ioStats  disk.IOStats
	volumes  []disk.Volume

	cpuHist []float64
	gpuHist []float64
	silicon *SiliconField

	ramView      RAMViewMode
	graphMode    GraphMode
	groupMode    bool
	sortMode     grouping.SortMode
	topFragsMode bool
	showHelp     bool
	showDisks    bool
	collecting   bool

	procSelected int
	procScroll   int
	diskSelected int
	demoZoom     int

	// Cached process/group rows & RAM slices (recomputed only on 1s telemetry tick or sort/mode change, never on 6 FPS anim ticks)
	cachedRows       []ProcRow
	cachedSlices     []RAMSlice
	cachedOtherBytes uint64
	cachedOtherCount int
	rowsDirty        bool
}

// NewModel initializes the read-only telemetry collectors and TUI state.
func NewModel(cfg Config) *Model {
	if cfg.Interval < 200*time.Millisecond {
		cfg.Interval = time.Second
	}
	w, h := cfg.Width, cfg.Height
	if w <= 0 {
		w = 114
	}
	if h <= 0 {
		h = 34
	}

	ctx, cancel := context.WithCancel(context.Background())
	m := &Model{
		cfg:       cfg,
		ctx:       ctx,
		cancel:    cancel,
		width:     w,
		height:    h,
		ramView:   cfg.RAMView,
		graphMode: cfg.GraphMode,
		silicon:   NewSiliconField(),
		groupMode: true,
		sortMode:  grouping.SortByMem,
		pinner:    grouping.NewColorPinner(len(cfg.Theme.ProcColors)),
		demoZoom:  1,
		rowsDirty: true,
	}

	if cfg.Demo {
		m.demoGen = NewDemoGenerator()
		m.cpuHist, m.gpuHist = m.demoGen.SeedHistory(historySize)
		m.sysSnap, m.gpuStats, m.diskSnap, m.ioStats = m.demoGen.Next()
		m.volumes = []disk.Volume{
			m.diskSnap.Volume,
			{Device: "/dev/nvme1n1p1", MountPoint: "/mnt/data", FSType: "ext4", TotalBytes: 1000 * 1024 * 1024 * 1024, UsedBytes: 420 * 1024 * 1024 * 1024, FreeBytes: 580 * 1024 * 1024 * 1024},
		}
		m.seedSilicon(12)
		return m
	}

	m.sysCol = sysinfo.NewCollector()
	m.gpuCol = gpu.NewCollector()
	m.ioTracker = disk.NewIOTracker()
	m.dockerCache = sysinfo.NewDockerCache()

	vols, _ := disk.ListVolumes()
	m.volumes = vols
	var chosen disk.Volume
	if len(vols) > 0 {
		chosen = vols[0]
		if cfg.DiskDev != "" {
			for i, v := range vols {
				if strings.EqualFold(v.Device, cfg.DiskDev) || strings.EqualFold(v.MountPoint, cfg.DiskDev) {
					chosen = v
					m.diskSelected = i
					break
				}
			}
		}
	}
	m.mapper = disk.NewLiveMapper(chosen, cfg.ScanRoot, disk.DefaultBlocks)
	m.mapper.Start(ctx)

	// Take initial synchronous sample so frame 1 is immediately populated
	m.sampleOnce()
	m.seedSilicon(12)
	return m
}

func (m *Model) seedSilicon(steps int) {
	if m.silicon == nil {
		return
	}
	w, h := m.width, m.height
	if w < 64 {
		w = 114
	}
	if h < 22 {
		h = 34
	}
	waveW, halfH := m.computeGraphDims(w, h)
	gpuUtil := m.gpuVisualPct()
	for i := 0; i < steps; i++ {
		m.silicon.Step(waveW, halfH, m.sysSnap.CPU.PerCorePct, m.sysSnap.CPU.UsagePct, gpuUtil, m.sysSnap.CPU.Cores)
	}
}

func (m *Model) gpuVisualPct() float64 {
	if !m.gpuStats.Available {
		return 0
	}
	if m.gpuStats.HasUtil {
		return m.gpuStats.UtilPct
	}
	if m.gpuStats.HasGTAwake {
		return m.gpuStats.GTAwakePct
	}
	return 0
}

type metaToggler interface {
	SetNeedMeta(bool)
}

func hasAnyContainer(procs []sysinfo.ProcessInfo) bool {
	for i := range procs {
		if procs[i].ContainerID != "" {
			return true
		}
	}
	return false
}

func (m *Model) computeGraphDims(w, h int) (waveW, halfH int) {
	topH := 15
	if h < 26 {
		topH = 13
	} else if h > 36 {
		topH = int(math.Round(float64(h) * 0.42))
		if topH < 15 {
			topH = 15
		}
		if topH > 25 {
			topH = 25
		}
		if topH%2 == 0 {
			topH--
		}
	}
	halfH = (topH - 6) / 2
	if halfH < 3 {
		halfH = 3
	}
	ramRows := halfH*2 + 1
	ramW := 22
	if m.ramView == RAMViewDonut {
		ramW = (ramRows+1)*2 + 2
		maxDonutW := w/3 - 2
		if ramW > maxDonutW {
			ramW = maxDonutW
		}
		if ramW < 18 {
			ramW = 18
		}
		if ramW%2 == 1 {
			ramW--
		}
	} else {
		ramW = int(math.Round(float64(w) * 0.22))
		if ramW < 22 {
			ramW = 22
		}
		if ramW > 52 {
			ramW = 52
		}
		if w-ramW-8 < 42 {
			ramW = max(18, w-50)
		}
	}
	ramEnd := 3 + ramW
	waveX := ramEnd + 2
	if m.ramView == RAMViewDonut {
		waveX = max(11, ramEnd-3)
	}
	waveW = w - 2 - waveX
	if waveW < 8 {
		waveW = 8
	}
	return waveW, halfH
}

// Close releases background watchers, GPU PMU handles, disk I/O handles, and goroutines cleanly.
func (m *Model) Close() {
	if m.mapper != nil {
		m.mapper.Stop()
	}
	if m.gpuCol != nil {
		_ = m.gpuCol.Close()
	}
	if m.ioTracker != nil {
		_ = m.ioTracker.Close()
	}
	if m.cancel != nil {
		m.cancel()
	}
}

// Refresh synchronously collects a fresh sample (used by --once mode) and seeds visualizers.
func (m *Model) Refresh() {
	m.sampleOnce()
	if m.graphMode == GraphSilicon && m.silicon != nil {
		m.seedSilicon(12)
	}
}

func (m *Model) sampleOnce() {
	if m.cfg.Demo {
		m.sysSnap, m.gpuStats, m.diskSnap, m.ioStats = m.demoGen.Next()
		m.diskSnap.Zoom = m.demoZoom
		m.pushHistory(m.sysSnap.CPU.UsagePct/100.0, m.gpuStats.UtilPct/100.0)
		return
	}
	if snap, err := m.sysCol.Collect(); err == nil {
		m.sysSnap = snap
		m.rowsDirty = true
		if m.dockerCache != nil && m.groupMode && hasAnyContainer(snap.Processes) {
			m.dockerCache.RefreshAsync()
		}
	}
	m.gpuStats = m.gpuCol.Collect()
	m.ioStats = m.ioTracker.Sample()
	if vols, err := disk.ListVolumes(); err == nil && len(vols) > 0 {
		m.volumes = vols
		for _, v := range vols {
			if m.mapper != nil {
				m.mapper.UpdateVolumeStats(v)
			}
		}
	}
	if m.mapper != nil {
		m.diskSnap = m.mapper.Snapshot()
	}
	m.pushHistory(m.sysSnap.CPU.UsagePct/100.0, m.gpuVisualPct()/100.0)
}

func (m *Model) pushHistory(cpuVal, gpuVal float64) {
	m.cpuHist = append(m.cpuHist, clamp01(cpuVal))
	if len(m.cpuHist) > historySize {
		m.cpuHist = m.cpuHist[len(m.cpuHist)-historySize:]
	}
	m.gpuHist = append(m.gpuHist, clamp01(gpuVal))
	if len(m.gpuHist) > historySize {
		m.gpuHist = m.gpuHist[len(m.gpuHist)-historySize:]
	}
}

func (m *Model) Init() tea.Cmd {
	if m.graphMode == GraphSilicon {
		return tea.Batch(m.tickCmd(), m.animTickCmd())
	}
	return m.tickCmd()
}

func (m *Model) tickCmd() tea.Cmd {
	return tea.Tick(m.cfg.Interval, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func (m *Model) animTickCmd() tea.Cmd {
	return tea.Tick(animInterval, func(t time.Time) tea.Msg {
		return animTickMsg(t)
	})
}

func (m *Model) collectAsyncCmd(wantDocker bool) tea.Cmd {
	return func() tea.Msg {
		if m.cfg.Demo {
			s, g, d, io := m.demoGen.Next()
			d.Zoom = m.demoZoom
			return sampleMsg{sys: s, gpu: g, disk: d, io: io, vols: m.volumes}
		}
		var out sampleMsg
		if s, err := m.sysCol.Collect(); err == nil {
			out.sys = s
			if m.dockerCache != nil && wantDocker && hasAnyContainer(s.Processes) {
				m.dockerCache.RefreshAsync()
			}
		}
		out.gpu = m.gpuCol.Collect()
		out.io = m.ioTracker.Sample()
		if vols, err := disk.ListVolumes(); err == nil && len(vols) > 0 {
			out.vols = vols
			for _, v := range vols {
				if m.mapper != nil {
					m.mapper.UpdateVolumeStats(v)
				}
			}
		}
		if m.mapper != nil {
			out.disk = m.mapper.Snapshot()
		}
		return out
	}
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = msg.Width
		}
		if msg.Height > 0 {
			m.height = msg.Height
		}
		return m, nil

	case tickMsg:
		// Keep at most one telemetry collection in flight so slow polls (e.g. nvidia-smi) never overlap
		if m.collecting {
			return m, m.tickCmd()
		}
		m.collecting = true
		return m, tea.Batch(m.collectAsyncCmd(m.groupMode), m.tickCmd())

	case animTickMsg:
		if m.graphMode != GraphSilicon {
			return m, nil
		}
		waveW, halfH := m.computeGraphDims(m.width, m.height)
		m.silicon.Step(waveW, halfH, m.sysSnap.CPU.PerCorePct, m.sysSnap.CPU.UsagePct, m.gpuVisualPct(), m.sysSnap.CPU.Cores)
		return m, m.animTickCmd()

	case sampleMsg:
		m.collecting = false
		if msg.sys.Mem.Total > 0 || len(msg.sys.Processes) > 0 {
			m.sysSnap = msg.sys
			m.rowsDirty = true
		}
		m.gpuStats = msg.gpu
		m.ioStats = msg.io
		if len(msg.vols) > 0 {
			m.volumes = msg.vols
		}
		if len(msg.disk.Cells) > 0 || msg.disk.Volume.TotalBytes > 0 {
			m.diskSnap = msg.disk
		}
		m.pushHistory(m.sysSnap.CPU.UsagePct/100.0, m.gpuVisualPct()/100.0)
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// Always allow quit
	switch key {
	case "ctrl+c", "q", "f10":
		return m, tea.Quit
	}

	// Overlay navigation
	if m.showHelp {
		if key == "esc" || key == "f1" || key == "?" || key == "enter" {
			m.showHelp = false
		}
		return m, nil
	}

	if m.showDisks {
		switch key {
		case "esc", "f2", "d":
			m.showDisks = false
		case "up", "k":
			if m.diskSelected > 0 {
				m.diskSelected--
			}
		case "down", "j":
			if m.diskSelected < len(m.volumes)-1 {
				m.diskSelected++
			}
		case "enter":
			if m.diskSelected >= 0 && m.diskSelected < len(m.volumes) {
				v := m.volumes[m.diskSelected]
				if m.mapper != nil {
					m.mapper.SwitchVolume(m.ctx, v, "")
					m.diskSnap = m.mapper.Snapshot()
				} else if m.cfg.Demo {
					m.diskSnap.Volume = v
				}
			}
			m.showDisks = false
		}
		return m, nil
	}

	// Main dashboard read-only keys
	switch key {
	case "f1", "?":
		m.showHelp = !m.showHelp
	case "f2", "d":
		m.showDisks = !m.showDisks
	case "f3", "m":
		m.topFragsMode = !m.topFragsMode
	case "f5", "s":
		m.sortMode = (m.sortMode + 1) % 3
		m.procSelected = 0
		m.procScroll = 0
		m.rowsDirty = true
	case "f6", "g":
		m.groupMode = !m.groupMode
		if mt, ok := m.sysCol.(metaToggler); ok {
			mt.SetNeedMeta(m.groupMode)
		}
		m.procSelected = 0
		m.procScroll = 0
		m.rowsDirty = true
	case "v":
		if m.ramView == RAMViewMap {
			m.ramView = RAMViewDonut
		} else {
			m.ramView = RAMViewMap
		}
	case "w":
		if m.graphMode == GraphSilicon {
			m.graphMode = GraphWave
			return m, nil
		}
		m.graphMode = GraphSilicon
		m.seedSilicon(8)
		return m, m.animTickCmd()
	case "+", "=":
		if m.mapper != nil {
			m.mapper.ZoomIn()
			m.diskSnap = m.mapper.Snapshot()
		} else if m.cfg.Demo && m.demoZoom < 8 {
			m.demoZoom *= 2
			m.diskSnap.Zoom = m.demoZoom
		}
	case "-", "_":
		if m.mapper != nil {
			m.mapper.ZoomOut()
			m.diskSnap = m.mapper.Snapshot()
		} else if m.cfg.Demo && m.demoZoom > 1 {
			m.demoZoom /= 2
			m.diskSnap.Zoom = m.demoZoom
		}
	case "up", "k":
		if m.procSelected > 0 {
			m.procSelected--
		}
	case "down", "j":
		m.procSelected++
	case "home":
		m.procSelected = 0
		m.procScroll = 0
	}
	return m, nil
}

// RenderGrid builds the full 2D Grid frame for dimensions (w, h).
func (m *Model) RenderGrid(w, h int) *Grid {
	if w < 64 {
		w = 64
	}
	if h < 22 {
		h = 22
	}
	th := m.cfg.Theme
	g := NewGrid(w, h, th.Text)

	// ── HEADER BAR (Row 0) ──
	g.Put(1, 0, "SYSWATCH", th.Hi, true)
	hdrX := 10
	g.Put(hdrX, 0, AppVersion, th.Dim, false)
	if m.cfg.Demo {
		g.Put(hdrX+len(AppVersion)+1, 0, "DEMO", th.DiskFrag, true)
	}
	gpuLabel := "No GPU"
	if m.gpuStats.Available {
		gpuLabel = m.gpuStats.Name
	}
	nowStr := time.Now().Format("15:04:05")
	rightHdr := fmt.Sprintf("%s · %s · %s · %d×%d · %s",
		nonEmpty(m.sysSnap.Host.OS, "OS"),
		nonEmpty(m.sysSnap.Host.CPUModel, "CPU"),
		gpuLabel,
		w, h, nowStr)
	rx := w - 1 - len([]rune(rightHdr))
	if rx < 22 {
		rx = 22
	}
	g.PutTrunc(rx, 0, w-1-rx, rightHdr, th.Dim, false)

	// ── LAYOUT GEOMETRY (fully responsive to terminal size) ──
	topH := 15
	if h < 26 {
		topH = 13
	} else if h > 36 {
		topH = int(math.Round(float64(h) * 0.42))
		if topH < 15 {
			topH = 15
		}
		if topH > 25 {
			topH = 25
		}
		// Keep topH odd so CPU ↑ and GPU ↓ halves have identical height (halfH = (topH-6)/2)
		if topH%2 == 0 {
			topH--
		}
	}
	botY := 1 + topH
	botH := h - 1 - botY
	if botH < 8 {
		botH = 8
	}
	leftW := int(math.Round(float64(w) * 0.32))
	if leftW < 34 {
		leftW = 34
	}
	if leftW > 56 {
		leftW = 56
	}
	if w-leftW < 40 {
		leftW = max(28, w-40)
	}
	rightX := leftW
	rightW := w - leftW

	// Use cached process/group rows & RAM slices (rebuilt only on telemetry updates or sort/mode toggles)
	if m.rowsDirty {
		m.cachedRows, m.cachedSlices, m.cachedOtherBytes, m.cachedOtherCount = m.buildRowsAndSlices()
		m.rowsDirty = false
	}
	procRows, ramSlices, otherBytes, otherCount := m.cachedRows, m.cachedSlices, m.cachedOtherBytes, m.cachedOtherCount
	if m.procSelected >= len(procRows) && len(procRows) > 0 {
		m.procSelected = len(procRows) - 1
	}

	// ── UNIFIED PANORAMIC TOP BOX (RAM Map/Donut + Hugging Mirrored CPU↑/GPU↓ Wave) ──
	histSecs := int(m.cfg.Interval.Seconds() * 60)
	if histSecs <= 0 {
		histSecs = 60
	}
	topRightTitle := fmt.Sprintf("%s · %ds · %.1fs", FormatGiB(m.sysSnap.Mem.Total), histSecs, m.cfg.Interval.Seconds())
	g.Box(0, 1, w, topH, "mem · cpu ↑ / gpu ↓", topRightTitle, th.Border, th.Text, th.Subtext)

	halfH := (topH - 6) / 2
	if halfH < 3 {
		halfH = 3
	}
	ramRows := halfH*2 + 1 // 9 rows on default topH=15, grows up to 19 rows on tall screens

	// Responsive RAM visual width:
	// - Map mode stretches smoothly with terminal width (22..52 cols)
	// - Donut mode keeps a true 1:1 circle proportional to vertical rows (2*donutRows + 2), clamped to screen width
	ramW := 22
	if m.ramView == RAMViewDonut {
		ramW = (ramRows+1)*2 + 2
		maxDonutW := w/3 - 2
		if ramW > maxDonutW {
			ramW = maxDonutW
		}
		if ramW < 18 {
			ramW = 18
		}
		if ramW%2 == 1 {
			ramW--
		}
	} else {
		ramW = int(math.Round(float64(w) * 0.22))
		if ramW < 22 {
			ramW = 22
		}
		if ramW > 52 {
			ramW = 52
		}
		// Never crowd out the CPU/GPU waveform
		if w-ramW-8 < 42 {
			ramW = max(18, w-50)
		}
	}

	ramOx := 3
	ramEnd := ramOx + ramW
	divX := ramEnd + 1
	panelRightX := divX + 2

	// Mirrored CPU↑ / GPU↓ visualization: Silicon transistor cascades (default) or Braille waveform ('w')
	waveX := ramEnd + 2
	if m.ramView == RAMViewDonut {
		waveX = max(ramOx+8, ramEnd-3)
	}
	waveW := w - 2 - waveX
	if m.graphMode == GraphSilicon && m.silicon != nil {
		m.silicon.Draw(g, waveX, 3, waveW, halfH, th)
	} else {
		DrawMirroredBraille(g, waveX, 3, waveW, halfH, m.cpuHist, m.gpuHist, th)
	}

	// RAM visual on left side of top box (Default: 1:1 mini-square RAM map; 'v' toggles Donut)
	ramUsed := m.sysSnap.Mem.InUse
	if ramUsed == 0 {
		ramUsed = m.sysSnap.Mem.Used
	}
	usedPct := 0.0
	if m.sysSnap.Mem.Total > 0 {
		usedPct = float64(ramUsed) / float64(m.sysSnap.Mem.Total) * 100.0
	}
	if m.ramView == RAMViewDonut {
		centerTop := fmt.Sprintf("%2.0f%%", usedPct)
		centerBot := fmt.Sprintf("%s/%s", FormatBytesShort(ramUsed), FormatBytesShort(m.sysSnap.Mem.Total))
		DrawRAMDonut(g, ramOx, 2, ramW, ramRows+1, ramSlices, m.sysSnap.Mem.Total, centerTop, centerBot, th)
	} else {
		DrawRAMMap(g, ramOx, 2, ramW, ramRows, ramSlices, m.sysSnap.Mem.Total, usedPct, m.sysSnap.Mem.FragPct, m.sysSnap.Mem.HasFragPct, th)
	}

	// CPU Header line (row 2, calm single teal accent + pale yellow-green -> pale blue load bar)
	cx := panelRightX
	g.Put(cx, 2, "■", th.CPUHi, true)
	g.Put(cx+2, 2, "CPU ", th.Text, true)
	cpuPctStr := fmt.Sprintf("%3.0f%%", m.sysSnap.CPU.UsagePct)
	g.Put(cx+6, 2, cpuPctStr, th.CPUHi, true)

	metaX := cx + 11
	if metaX+10 < w-10 {
		DrawGradientBar(g, metaX, 2, 8, m.sysSnap.CPU.UsagePct/100.0, th)
		metaX += 10
	}
	if m.sysSnap.CPU.FreqGHz > 0 && metaX+10 < w-9 {
		fStr := fmt.Sprintf("%.2f GHz", m.sysSnap.CPU.FreqGHz)
		g.Put(metaX, 2, fStr, th.Subtext, false)
		metaX += len(fStr) + 2
	}
	if m.sysSnap.CPU.HasTemp && metaX+7 < w-9 {
		tStr := fmt.Sprintf("%.0f°C", m.sysSnap.CPU.TempC)
		g.Put(metaX, 2, tStr, th.Subtext, false)
		metaX += len([]rune(tStr)) + 2
	}
	if m.sysSnap.CPU.HasLoad && metaX+22 < w-9 {
		g.Put(metaX, 2, "Load ", th.Dim, false)
		g.Put(metaX+5, 2, fmt.Sprintf("%.2f %.2f %.2f", m.sysSnap.CPU.Load1, m.sysSnap.CPU.Load5, m.sysSnap.CPU.Load15), th.Subtext, false)
	}
	if w-8 > cx+12 {
		if m.graphMode == GraphSilicon {
			g.Put(w-7, 2, "DIE ↑", th.Dim, false)
		} else {
			g.Put(w-8, 2, "100% ↑", th.Dim, false)
		}
	}

	// Bottom two rows inside the unified top box
	r1 := 1 + topH - 3
	r2 := 1 + topH - 2

	// Left: Used + Cache + Swap (with pale yellow-green -> pale blue gradient bar)
	g.Put(ramOx, r1, "Used ", th.Dim, false)
	uStr := FormatBytesShort(ramUsed)
	g.Put(ramOx+5, r1, uStr, th.Text, true)
	cacheBytes := m.sysSnap.Mem.FileCache
	if cacheBytes == 0 {
		cacheBytes = m.sysSnap.Mem.Cache
	}
	if cacheBytes > 0 && ramOx+11+len(FormatBytesShort(cacheBytes))+2 < divX {
		g.Put(ramOx+11, r1, "■", th.CacheCol, false)
		g.Put(ramOx+13, r1, FormatBytesShort(cacheBytes), th.Dim, false)
	}
	g.Put(ramOx, r2, "Swap ", th.Dim, false)
	if m.sysSnap.Mem.SwapTotal > 0 {
		swStr := fmt.Sprintf("%s/%s ", FormatBytesShort(m.sysSnap.Mem.SwapUsed), FormatBytesShort(m.sysSnap.Mem.SwapTotal))
		g.Put(ramOx+5, r2, swStr, th.BarMid, false)
		barX := ramOx + 5 + len([]rune(swStr))
		barW := divX - 1 - barX
		if barW >= 4 {
			swRatio := clamp01(float64(m.sysSnap.Mem.SwapUsed) / float64(m.sysSnap.Mem.SwapTotal))
			DrawGradientBar(g, barX, r2, barW, swRatio, th)
		}
	} else {
		g.Put(ramOx+5, r2, "off", th.Dim, false)
	}

	g.PutRune(divX, r1, '│', th.Div, false)
	g.PutRune(divX, r2, '│', th.Div, false)

	// Right: GPU footer (honest Render busy% via PMU or N/A + independent GT awake%)
	gx := panelRightX
	g.Put(gx, r1, "■", th.GPUHi, true)
	gpuHdr := "GPU "
	if m.gpuStats.Available && m.gpuStats.HasUtil && m.gpuStats.UtilLabel != "" {
		gpuHdr = "GPU " + m.gpuStats.UtilLabel + " "
	}
	g.Put(gx+2, r1, gpuHdr, th.Text, true)
	gmx := gx + 2 + len(gpuHdr)
	if m.gpuStats.Available {
		if m.gpuStats.HasUtil {
			g.Put(gmx, r1, fmt.Sprintf("%3.0f%%", m.gpuStats.UtilPct), th.GPUHi, true)
			gmx += 5
			if !m.gpuStats.HasVRAM && gmx+10 < w-9 {
				DrawGradientBar(g, gmx, r1, 8, m.gpuStats.UtilPct/100.0, th)
				gmx += 10
			}
		} else {
			g.Put(gmx, r1, "N/A", th.Dim, false)
			gmx += 5
		}
		if m.gpuStats.FreqMHz > 0 && gmx+10 < w-9 {
			fs := fmt.Sprintf("%d MHz", m.gpuStats.FreqMHz)
			g.Put(gmx, r1, fs, th.Subtext, false)
			gmx += len(fs) + 2
		}
		if !m.gpuStats.HasUtil && m.gpuStats.HasGTAwake && gmx+14 < w-9 {
			g.Put(gmx, r1, "GT awake ", th.Dim, false)
			aw := fmt.Sprintf("%2.0f%%", m.gpuStats.GTAwakePct)
			g.Put(gmx+9, r1, aw, th.GPUHi, false)
			gmx += 9 + len(aw) + 1
			if gmx+10 < w-9 {
				DrawGradientBar(g, gmx, r1, 8, m.gpuStats.GTAwakePct/100.0, th)
				gmx += 10
			}
		}
		if m.gpuStats.HasTemp && gmx+7 < w-9 {
			ts := fmt.Sprintf("%.0f°C", m.gpuStats.TempC)
			g.Put(gmx, r1, ts, th.Subtext, false)
			gmx += len([]rune(ts)) + 2
		}
		if m.gpuStats.HasVRAM && m.gpuStats.VRAMTotal > 0 && gmx+22 < w-9 {
			g.Put(gmx, r1, "VRAM ", th.Dim, false)
			vs := fmt.Sprintf("%s/%s ", FormatBytesShort(m.gpuStats.VRAMUsed), FormatBytesShort(m.gpuStats.VRAMTotal))
			g.Put(gmx+5, r1, vs, th.GPUHi, true)
			bx := gmx + 5 + len([]rune(vs))
			if bx+11 < w-9 {
				vr := clamp01(float64(m.gpuStats.VRAMUsed) / float64(m.gpuStats.VRAMTotal))
				DrawGradientBar(g, bx, r1, 10, vr, th)
				gmx = bx + 12
			}
		}
		if m.gpuStats.HasPower && gmx+6 < w-9 {
			g.Put(gmx, r1, fmt.Sprintf("%.0fW", m.gpuStats.PowerW), th.Subtext, false)
		}
	} else {
		g.Put(gmx, r1, "N/A", th.Dim, false)
	}
	if w-8 > gx+12 {
		if m.graphMode == GraphSilicon {
			g.Put(w-8, r1, "SIMD ↓", th.Dim, false)
		} else {
			g.Put(w-8, r1, "100% ↓", th.Dim, false)
		}
	}

	if m.graphMode == GraphSilicon {
		cores := m.sysSnap.CPU.Cores
		if cores <= 0 {
			cores = len(m.sysSnap.CPU.PerCorePct)
		}
		dieLbl := fmt.Sprintf("SILICON CASCADE (%dC + L3)", cores)
		g.Put(gx, r2, dieLbl, th.Dim, false)
		rightHint := fmt.Sprintf("RAM:%s [v] · Mode:%s [w]", m.ramView.String(), m.graphMode.String())
		if gx+len(dieLbl)+2+len(rightHint) < w-1 {
			g.Put(w-2-len(rightHint), r2, rightHint, th.Dim, false)
		}
	} else {
		g.Put(gx, r2, "NOW", th.Dim, false)
		histLbl := fmt.Sprintf("HISTORY: %ds", histSecs)
		viewHint := fmt.Sprintf("RAM:%s [v] · Mode:wave [w]", m.ramView.String())
		if gx+6+len(viewHint) < w-2-len(histLbl)-2 {
			g.Put(gx+6, r2, viewHint, th.Dim, false)
		}
		g.Put(w-2-len(histLbl), r2, histLbl, th.Dim, false)
	}

	// ── BOTTOM-LEFT: PROCESSES / GROUPS ──
	DrawProcPanel(
		g, 0, botY, leftW, botH,
		procRows, m.procSelected, m.procScroll,
		m.sysSnap.TotalProcs, m.sysSnap.TotalThreads,
		m.sortMode.Label(), m.groupMode,
		otherBytes, otherCount, th,
	)

	// ── BOTTOM-RIGHT: FINE MINI-SQUARE DISK FRAGMENTATION MAP ──
	DrawDiskPanel(g, rightX, botY, rightW, botH, m.diskSnap, m.ioStats, m.topFragsMode, th)

	// ── FOOTER BAR (Strictly Read-Only Hotkeys) ──
	fy := h - 1
	g.Put(1, fy, "UP ", th.Dim, false)
	upStr := FormatDuration(m.sysSnap.CPU.Uptime)
	g.Put(4, fy, upStr, th.Subtext, false)
	fx := 4 + len(upStr) + 1
	g.PutRune(fx, fy, '│', th.Div, false)
	fx += 2

	zoom := m.diskSnap.Zoom
	if zoom < 1 {
		zoom = 1
	}
	grpLbl := "PIDs"
	if m.groupMode {
		grpLbl = "Groups"
	}
	gLbl := "Die"
	if m.graphMode == GraphWave {
		gLbl = "Wave"
	}
	hotkeys := []struct {
		key string
		lbl string
		col RGB
	}{
		{"F1", "Help", th.Hi},
		{"F2", "Disks", th.Hi},
		{"F3", "Frags", th.Hi},
		{"F5", "Sort", th.Hi},
		{"F6", grpLbl, th.Hi},
		{"v", "RAM", th.CPUHi},
		{"w", gLbl, th.CPUHi},
		{"+/-", fmt.Sprintf("%dx", zoom), th.CPUHi},
		{"F10/q", "Quit", th.Hi},
	}
	for _, hk := range hotkeys {
		need := len(hk.key) + 1 + len(hk.lbl) + 2
		if fx+need > w-1 {
			break
		}
		g.Put(fx, fy, hk.key, hk.col, true)
		fx += len(hk.key) + 1
		g.Put(fx, fy, hk.lbl, th.Dim, false)
		fx += len(hk.lbl) + 2
	}

	// Overlays on top
	if m.showDisks {
		DrawDiskSelectorOverlay(g, m.volumes, m.diskSelected, th)
	} else if m.showHelp {
		DrawHelpOverlay(g, th)
	}

	return g
}

func (m *Model) buildRowsAndSlices() ([]ProcRow, []RAMSlice, uint64, int) {
	th := m.cfg.Theme
	palette := th.ProcColors
	if len(palette) == 0 {
		palette = DefaultTheme().ProcColors
	}

	var dockerNames map[string]string
	if m.dockerCache != nil && !m.cfg.Demo && m.groupMode {
		// Strictly non-blocking read of last ready container name map
		dockerNames = m.dockerCache.CachedNames()
	}

	var rows []ProcRow
	var slices []RAMSlice
	var otherBytes uint64
	var otherCount int

	if m.groupMode {
		groups := grouping.BuildGroups(m.sysSnap.Processes, dockerNames, m.sortMode)
		m.pinner.Pin(groups)

		for _, grp := range groups {
			if grp.Key == grouping.OtherLabel {
				otherBytes = grp.MemBytes
				otherCount = grp.Count
				continue
			}
			col := th.Dim
			colored := false
			if grp.ColorIndex >= 0 && grp.ColorIndex < len(palette) {
				col = palette[grp.ColorIndex]
				colored = true
			}
			rows = append(rows, ProcRow{
				PID:      grp.LeadPID,
				Name:     grp.Key,
				MemBytes: grp.MemBytes,
				CPUPct:   grp.CPUPct,
				Count:    grp.Count,
				Color:    col,
				Colored:  colored,
			})
			if colored && grp.MemBytes > 0 {
				slices = append(slices, RAMSlice{Bytes: grp.MemBytes, Color: col})
			}
		}
	} else {
		procs := make([]sysinfo.ProcessInfo, len(m.sysSnap.Processes))
		copy(procs, m.sysSnap.Processes)
		sort.Slice(procs, func(i, j int) bool {
			switch m.sortMode {
			case grouping.SortByCPU:
				if procs[i].CPUPct != procs[j].CPUPct {
					return procs[i].CPUPct > procs[j].CPUPct
				}
				return procs[i].MemBytes > procs[j].MemBytes
			case grouping.SortByPID:
				return procs[i].PID < procs[j].PID
			default:
				if procs[i].MemBytes != procs[j].MemBytes {
					return procs[i].MemBytes > procs[j].MemBytes
				}
				return procs[i].PID < procs[j].PID
			}
		})

		// Pin colors for top processes by name+pid so colors stay stable
		topGroups := make([]grouping.Group, 0, min(len(procs), len(palette)))
		for i := 0; i < len(procs) && i < len(palette); i++ {
			topGroups = append(topGroups, grouping.Group{Key: fmt.Sprintf("%s#%d", procs[i].Name, procs[i].PID), MemBytes: procs[i].MemBytes})
		}
		m.pinner.Pin(topGroups)

		for i, p := range procs {
			col := th.Dim
			colored := false
			if i < len(topGroups) && topGroups[i].ColorIndex >= 0 && topGroups[i].ColorIndex < len(palette) {
				col = palette[topGroups[i].ColorIndex]
				colored = true
			}
			rows = append(rows, ProcRow{
				PID:      p.PID,
				Name:     p.Name,
				MemBytes: p.MemBytes,
				CPUPct:   p.CPUPct,
				Count:    1,
				Color:    col,
				Colored:  colored,
			})
			if colored && p.MemBytes > 0 {
				slices = append(slices, RAMSlice{Bytes: p.MemBytes, Color: col})
			} else if i >= len(palette) {
				otherBytes += p.MemBytes
				otherCount++
			}
		}
	}

	if otherBytes > 0 {
		slices = append(slices, RAMSlice{Bytes: otherBytes, Color: th.Dim})
	}
	cacheBytes := m.sysSnap.Mem.FileCache
	if cacheBytes == 0 {
		cacheBytes = m.sysSnap.Mem.Cache
	}
	if cacheBytes > 0 {
		slices = append(slices, RAMSlice{Bytes: cacheBytes, Color: th.CacheCol})
	}
	return rows, slices, otherBytes, otherCount
}

func (m *Model) View() string {
	return m.RenderGrid(m.width, m.height).ToANSI(m.cfg.Theme.Mono)
}

// RenderOnce renders a single frame at the specified size (used by --once CLI flag and tests).
func (m *Model) RenderOnce(w, h int) string {
	return m.RenderGrid(w, h).ToANSI(m.cfg.Theme.Mono)
}

func nonEmpty(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
