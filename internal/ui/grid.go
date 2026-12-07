package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

type cell struct {
	ch    rune
	fg    RGB
	bg    RGB
	hasBg bool
	bold  bool
}

// Grid is a fixed-size 2D terminal canvas that renders exact btop-style boxes without overflow.
type Grid struct {
	W, H      int
	cells     []cell
	defaultFg RGB
}

// NewGrid allocates a WxH character grid.
func NewGrid(w, h int, defaultFg RGB) *Grid {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	cells := make([]cell, w*h)
	for i := range cells {
		cells[i] = cell{ch: ' ', fg: defaultFg}
	}
	return &Grid{W: w, H: h, cells: cells, defaultFg: defaultFg}
}

// Put writes a UTF-8 string starting at (x, y) clipped to grid bounds.
func (g *Grid) Put(x, y int, s string, fg RGB, bold bool) {
	if y < 0 || y >= g.H {
		return
	}
	col := x
	for _, r := range s {
		if col >= g.W {
			break
		}
		if col >= 0 {
			c := &g.cells[y*g.W+col]
			c.ch = r
			c.fg = fg
			c.hasBg = false
			c.bold = bold
		}
		col++
	}
}

// PutBg writes a string with an explicit background RGB color.
func (g *Grid) PutBg(x, y int, s string, fg, bg RGB, bold bool) {
	if y < 0 || y >= g.H {
		return
	}
	col := x
	for _, r := range s {
		if col >= g.W {
			break
		}
		if col >= 0 {
			c := &g.cells[y*g.W+col]
			c.ch = r
			c.fg = fg
			c.bg = bg
			c.hasBg = true
			c.bold = bold
		}
		col++
	}
}

// PutRuneBg sets a single rune cell with fg and bg colors.
func (g *Grid) PutRuneBg(x, y int, r rune, fg, bg RGB, bold bool) {
	if x < 0 || x >= g.W || y < 0 || y >= g.H {
		return
	}
	g.cells[y*g.W+x] = cell{ch: r, fg: fg, bg: bg, hasBg: true, bold: bold}
}

// PutRune sets a single rune cell without overriding background.
func (g *Grid) PutRune(x, y int, r rune, fg RGB, bold bool) {
	if x < 0 || x >= g.W || y < 0 || y >= g.H {
		return
	}
	g.cells[y*g.W+x] = cell{ch: r, fg: fg, hasBg: false, bold: bold}
}

// PutTrunc writes s clipped to maxCols runes (adding "…" if truncated).
func (g *Grid) PutTrunc(x, y, maxCols int, s string, fg RGB, bold bool) {
	if maxCols <= 0 {
		return
	}
	g.Put(x, y, TruncateRunes(s, maxCols), fg, bold)
}

// PutTruncBg writes s clipped to maxCols runes with background color.
func (g *Grid) PutTruncBg(x, y, maxCols int, s string, fg, bg RGB, bold bool) {
	if maxCols <= 0 {
		return
	}
	g.PutBg(x, y, TruncateRunes(s, maxCols), fg, bg, bold)
}

// FillBg fills a rectangular area with spaces and a background color.
func (g *Grid) FillBg(x, y, w, h int, fg, bg RGB) {
	for row := y; row < y+h; row++ {
		if row < 0 || row >= g.H {
			continue
		}
		for col := x; col < x+w; col++ {
			if col < 0 || col >= g.W {
				continue
			}
			g.cells[row*g.W+col] = cell{ch: ' ', fg: fg, bg: bg, hasBg: true}
		}
	}
}

// Box draws a btop-style rounded frame with embedded ┤title├ headers.
func (g *Grid) Box(x, y, w, h int, title, rightTitle string, borderCol, titleCol, subCol RGB) {
	if w < 2 || h < 2 {
		return
	}
	g.Put(x, y, "╭"+strings.Repeat("─", w-2)+"╮", borderCol, false)
	for row := y + 1; row < y+h-1; row++ {
		g.PutRune(x, row, '│', borderCol, false)
		g.PutRune(x+w-1, row, '│', borderCol, false)
	}
	g.Put(x, y+h-1, "╰"+strings.Repeat("─", w-2)+"╯", borderCol, false)

	maxTitle := w - 8
	if title != "" && maxTitle > 2 {
		t := TruncateRunes(title, maxTitle)
		tr := []rune(t)
		g.PutRune(x+2, y, '┤', borderCol, false)
		g.Put(x+3, y, t, titleCol, true)
		g.PutRune(x+3+len(tr), y, '├', borderCol, false)

		if rightTitle != "" {
			availRight := w - 8 - len(tr) - 2
			if availRight > 3 {
				rt := TruncateRunes(rightTitle, availRight)
				rtr := []rune(rt)
				rx := x + w - 3 - len(rtr)
				g.PutRune(rx-1, y, '┤', borderCol, false)
				g.Put(rx, y, rt, subCol, false)
				g.PutRune(rx+len(rtr), y, '├', borderCol, false)
			}
		}
	} else if rightTitle != "" && w > 8 {
		rt := TruncateRunes(rightTitle, w-8)
		rtr := []rune(rt)
		rx := x + w - 3 - len(rtr)
		g.PutRune(rx-1, y, '┤', borderCol, false)
		g.Put(rx, y, rt, subCol, false)
		g.PutRune(rx+len(rtr), y, '├', borderCol, false)
	}
}

// ToANSI serializes the grid into compact truecolor ANSI escape sequences (or plain monochrome if mono=true).
func (g *Grid) ToANSI(mono bool) string {
	var b strings.Builder
	b.Grow(g.W * g.H * 4)

	for y := 0; y < g.H; y++ {
		if y > 0 {
			b.WriteByte('\n')
		}
		if mono {
			for x := 0; x < g.W; x++ {
				b.WriteRune(g.cells[y*g.W+x].ch)
			}
			continue
		}
		var prev cell
		hasPrev := false
		for x := 0; x < g.W; x++ {
			c := g.cells[y*g.W+x]
			if !hasPrev || c.fg != prev.fg || c.bg != prev.bg || c.hasBg != prev.hasBg || c.bold != prev.bold {
				b.WriteString("\x1b[0")
				if c.bold {
					b.WriteString(";1")
				}
				b.WriteString(";38;2;")
				b.WriteString(strconv.Itoa(int(c.fg.R)))
				b.WriteByte(';')
				b.WriteString(strconv.Itoa(int(c.fg.G)))
				b.WriteByte(';')
				b.WriteString(strconv.Itoa(int(c.fg.B)))
				if c.hasBg {
					b.WriteString(";48;2;")
					b.WriteString(strconv.Itoa(int(c.bg.R)))
					b.WriteByte(';')
					b.WriteString(strconv.Itoa(int(c.bg.G)))
					b.WriteByte(';')
					b.WriteString(strconv.Itoa(int(c.bg.B)))
				} else {
					b.WriteString(";49")
				}
				b.WriteByte('m')
				prev = c
				hasPrev = true
			}
			b.WriteRune(c.ch)
		}
		b.WriteString("\x1b[0m")
	}
	return b.String()
}

// ToPlain returns the grid characters without ANSI escape codes (for unit tests).
func (g *Grid) ToPlain() string {
	return g.ToANSI(true)
}

// TruncateRunes clips a string to at most maxRunes runes.
func TruncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(rs[:maxRunes-1]) + "…"
}

// FormatBytesShort formats bytes compactly (e.g. "11.8G", "412M", "64K").
func FormatBytesShort(b uint64) string {
	const (
		kiB = 1024.0
		miB = kiB * 1024.0
		giB = miB * 1024.0
		tiB = giB * 1024.0
	)
	v := float64(b)
	switch {
	case v >= tiB:
		return fmt.Sprintf("%.1fT", v/tiB)
	case v >= giB:
		if v >= 100*giB {
			return fmt.Sprintf("%.0fG", v/giB)
		}
		return fmt.Sprintf("%.1fG", v/giB)
	case v >= miB:
		if v >= 100*miB {
			return fmt.Sprintf("%.0fM", v/miB)
		}
		return fmt.Sprintf("%.1fM", v/miB)
	case v >= kiB:
		return fmt.Sprintf("%.0fK", v/kiB)
	default:
		return fmt.Sprintf("%dB", b)
	}
}

// FormatGiB formats bytes in GiB with one decimal (e.g. "16.0 GiB").
func FormatGiB(b uint64) string {
	return fmt.Sprintf("%.1f GiB", float64(b)/(1024.0*1024.0*1024.0))
}

// FormatDuration formats uptime concisely (e.g. "4d 12h 19m").
func FormatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalMin := int(d.Minutes())
	days := totalMin / (60 * 24)
	hours := (totalMin % (60 * 24)) / 60
	mins := totalMin % 60
	if days > 0 {
		return fmt.Sprintf("%dd %dh %02dm", days, hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh %02dm", hours, mins)
	}
	return fmt.Sprintf("%dm", mins)
}

// FormatIntSpaces formats integers with narrow space grouping (e.g. "14 820").
func FormatIntSpaces(n int) string {
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		return s
	}
	var out strings.Builder
	rem := len(s) % 3
	if rem > 0 {
		out.WriteString(s[:rem])
		if len(s) > rem {
			out.WriteByte(' ')
		}
	}
	for i := rem; i < len(s); i += 3 {
		if i > rem {
			out.WriteByte(' ')
		}
		out.WriteString(s[i : i+3])
	}
	return out.String()
}
