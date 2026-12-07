package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/astro1961/syswatch/internal/ui"
)

func main() {
	var (
		interval = flag.Duration("interval", time.Second, "telemetry refresh interval (e.g. 1s, 500ms)")
		diskDev  = flag.String("disk", "", "volume device or mount point to monitor (e.g. /dev/nvme0n1p2, /, C:\\)")
		scanRoot = flag.String("scan-root", "", "directory root to scan for real physical extents (default: home on target volume)")
		ramView  = flag.String("ram-view", "map", "initial RAM view: map (mini-squares) or donut")
		graph    = flag.String("graph", "silicon", "initial CPU/GPU panel: silicon (transistor cascade) or wave (Braille histogram)")
		theme    = flag.String("theme", "", "path to a btop .theme file (auto-detects ~/.config/btop/themes/current.theme)")
		mono     = flag.Bool("mono", false, "disable ANSI colors (plain monochrome output)")
		demo     = flag.Bool("demo", false, "run with animated demo telemetry")
		once     = flag.Bool("once", false, "render a single frame to stdout and exit")
		width    = flag.Int("width", 114, "frame width for --once mode")
		height   = flag.Int("height", 34, "frame height for --once mode")
		version  = flag.Bool("version", false, "print syswatch version and exit")
	)
	flag.Parse()

	if *version {
		fmt.Printf("syswatch %s (read-only system & disk fragmentation monitor)\n", ui.AppVersion)
		return
	}

	viewMode := ui.RAMViewMap
	if strings.EqualFold(strings.TrimSpace(*ramView), "donut") {
		viewMode = ui.RAMViewDonut
	}
	graphMode := ui.GraphSilicon
	if strings.EqualFold(strings.TrimSpace(*graph), "wave") {
		graphMode = ui.GraphWave
	}

	th := ui.LoadTheme(*theme, *mono)
	cfg := ui.Config{
		Interval:  *interval,
		DiskDev:   *diskDev,
		ScanRoot:  *scanRoot,
		RAMView:   viewMode,
		GraphMode: graphMode,
		Theme:     th,
		Demo:      *demo,
		Width:     *width,
		Height:    *height,
	}

	model := ui.NewModel(cfg)
	defer model.Close()

	if *once {
		if !*demo {
			// Give background FIEMAP/extents scanner & CPU/IO delta a brief moment to populate real data
			time.Sleep(500 * time.Millisecond)
			model.Refresh()
		}
		fmt.Println(model.RenderOnce(*width, *height))
		return
	}

	p := tea.NewProgram(model, tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "syswatch error: %v\n", err)
		os.Exit(1)
	}
}
