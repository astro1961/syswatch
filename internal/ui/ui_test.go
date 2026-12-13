package ui

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestApplyBtopTheme(t *testing.T) {
	sample := `
# Catppuccin Mocha
theme[main_bg]="#1e1e2e"
theme[main_fg]="#cdd6f4"
theme[hi_fg]="#89b4fa"
theme[cpu_start]="#94e2d5"
theme[cpu_end]="#cba6f7"
`
	th := DefaultTheme()
	ApplyBtopTheme(&th, sample)
	if th.Bg != (RGB{0x1e, 0x1e, 0x2e}) {
		t.Fatalf("unexpected main_bg: %+v", th.Bg)
	}
	if th.CPUHi != (RGB{0x94, 0xe2, 0xd5}) {
		t.Fatalf("unexpected cpu_start: %+v", th.CPUHi)
	}
	if th.GPUHi != (RGB{0xcb, 0xa6, 0xf7}) {
		t.Fatalf("unexpected cpu_end: %+v", th.GPUHi)
	}
}

func TestRenderGridInvariants(t *testing.T) {
	sizes := [][2]int{
		{90, 30},
		{114, 34},
		{150, 44},
		{200, 55},
		{240, 65},
	}
	modes := []RAMViewMode{RAMViewMap, RAMViewDonut}
	graphModes := []GraphMode{GraphSilicon, GraphWave}

	for _, gMode := range graphModes {
		for _, mode := range modes {
			for _, sz := range sizes {
				w, h := sz[0], sz[1]
				m := NewModel(Config{
					Interval:  time.Second,
					RAMView:   mode,
					GraphMode: gMode,
					Theme:     DefaultTheme(),
					Demo:      true,
					Width:     w,
					Height:    h,
				})
				defer m.Close()

				g := m.RenderGrid(w, h)
				plain := g.ToPlain()
				lines := strings.Split(plain, "\n")
				if len(lines) != h {
					t.Fatalf("graph=%v mode=%v size=%dx%d: expected %d lines, got %d", gMode, mode, w, h, h, len(lines))
				}
				for i, line := range lines {
					if rc := utf8.RuneCountInString(line); rc != w {
						t.Fatalf("graph=%v mode=%v size=%dx%d line %d: expected %d runes, got %d: %q", gMode, mode, w, h, i, w, rc, line)
					}
				}
				// Verify strictly read-only: no Kill hotkey anywhere
				if strings.Contains(plain, "F9 Kill") {
					t.Fatalf("read-only violation: found 'F9 Kill' in rendered frame")
				}
				// Verify box titles present
				if !strings.Contains(plain, "mem · cpu ↑ / gpu ↓") {
					t.Fatalf("missing top panel title at %dx%d", w, h)
				}
				if !strings.Contains(plain, "disk map") {
					t.Fatalf("missing disk map title at %dx%d", w, h)
				}
			}
		}
	}
}

func TestRenderMonoAndOverlays(t *testing.T) {
	m := NewModel(Config{
		Interval: time.Second,
		RAMView:  RAMViewMap,
		Theme:    LoadTheme("", true),
		Demo:     true,
		Width:    114,
		Height:   34,
	})
	defer m.Close()

	ansi := m.RenderOnce(114, 34)
	if strings.Contains(ansi, "\x1b[") {
		t.Fatalf("mono mode must not emit ANSI escape sequences")
	}

	// Verify Help and Disk overlays render cleanly without panics or dimension drift
	m.showHelp = true
	if !strings.Contains(m.RenderGrid(114, 34).ToPlain(), "Strictly read-only") {
		t.Fatalf("expected read-only notice in help overlay")
	}
	m.showHelp = false
	m.showDisks = true
	if !strings.Contains(m.RenderGrid(114, 34).ToPlain(), "select disk volume") {
		t.Fatalf("expected disk selector overlay title")
	}
	m.showDisks = false
	m.topFragsMode = true
	if !strings.Contains(m.RenderGrid(114, 34).ToPlain(), "top fragmented files") {
		t.Fatalf("expected top fragmented files header")
	}
}

func TestDrawProcPanelLargePIDNoCollision(t *testing.T) {
	th := LoadTheme("", true)
	g := NewGrid(40, 10, th.Text)
	rows := []ProcRow{
		{PID: 4194304, Name: "herdr-app", MemBytes: 256 * 1024 * 1024, CPUPct: 12.5, Count: 1, Color: th.Text, Colored: true},
		{PID: 837966, Name: "browser", MemBytes: 512 * 1024 * 1024, CPUPct: 4.2, Count: 16, Color: th.Text, Colored: true},
	}
	DrawProcPanel(g, 0, 0, 40, 10, rows, 0, 0, 17, 120, "↓ MEM", true, 0, 0, th)
	plain := g.ToPlain()
	if !strings.Contains(plain, "4194304 herdr-app") {
		t.Fatalf("expected space between 7-digit PID and process name, got:\n%s", plain)
	}
	if !strings.Contains(plain, "    16x browser") {
		t.Fatalf("expected aligned group count before group name, got:\n%s", plain)
	}
}

func TestRefreshSeedsSiliconInOnceMode(t *testing.T) {
	m := NewModel(Config{
		Interval:  time.Second,
		RAMView:   RAMViewMap,
		GraphMode: GraphSilicon,
		Theme:     LoadTheme("", true),
		Demo:      true,
		Width:     114,
		Height:    34,
	})
	defer m.Close()

	// Reset silicon to empty state (simulating baseline 0% CPU on first live sample)
	m.silicon = NewSiliconField()
	m.Refresh()

	plain := m.RenderGrid(114, 34).ToPlain()
	hasBraille := false
	for _, r := range plain {
		if r >= 0x2801 && r <= 0x28FF {
			hasBraille = true
			break
		}
	}
	if !hasBraille {
		t.Fatalf("expected Refresh() to seed Silicon Cascade with active Braille glyphs")
	}
}
