package ui

import (
	"fmt"
	"math"
	"strings"

	"github.com/astro1961/syswatch/internal/disk"
)

// DrawDiskPanel draws the bottom-right high-density 1:1 mini-square disk fragmentation map
// (or the F3 Top Fragmented Files read-only table).
func DrawDiskPanel(g *Grid, x, y, w, h int, snap disk.FragSnapshot, io disk.IOStats, topFragsMode bool, th Theme) {
	dev := snap.Volume.Device
	if dev == "" {
		dev = snap.Volume.MountPoint
	}
	if dev == "" {
		dev = "/"
	}
	title := fmt.Sprintf("disk map · %s (%s)", dev, snap.Volume.FSType)
	if topFragsMode {
		title = fmt.Sprintf("top fragmented files · %s", dev)
	}

	badge := snap.Source
	if badge == "" {
		badge = "FIEMAP LIVE"
	}
	if snap.Scanning {
		badge += " ◌"
	} else {
		badge += " ●"
	}
	g.Box(x, y, w, h, title, badge, th.Border, th.Text, th.Subtext)

	innerW := w - 2
	if innerW < 24 || h < 8 {
		return
	}

	if topFragsMode {
		drawTopFragsTable(g, x, y, w, h, snap, th)
		return
	}

	// Reserve 4 rows at the bottom inside the box: 1 spacer + legend + 2 telemetry lines.
	// Stretch both width and height to fill the entire disk panel cleanly on any terminal size.
	mapTermRows := h - 6
	if mapTermRows < 3 {
		mapTermRows = 3
	}

	// Start with 4-digit address gutter ("0000  "); switch to 5-digit if total mini-squares >= 10000
	addrDigits := 4
	colsHD := innerW - (addrDigits + 4)
	if colsHD < 16 {
		colsHD = 16
	}
	if colsHD*mapTermRows*2 >= 10000 {
		addrDigits = 5
		colsHD = innerW - (addrDigits + 4)
		if colsHD < 16 {
			colsHD = 16
		}
	}
	gridX := x + 2 + addrDigits + 2
	subRows := mapTermRows * 2
	totalGridCells := colsHD * subRows

	// Resample snap.Cells into totalGridCells so every terminal size renders cleanly
	gridCells := resampleDiskCells(snap.Cells, totalGridCells)

	colorForCell := func(c disk.CellSummary) (RGB, bool) {
		if c.Live {
			return th.DiskLive, true
		}
		if c.Occupancy < 0.04 {
			return RGB{}, false
		}
		// 2-color calm blend: sage green (contiguous) -> muted coral-rose (fragmented)
		base := Lerp(th.DiskOK, th.DiskFrag, clamp01(c.FragRatio*1.15))
		return Lerp(th.Bg, base, 0.35+0.65*clamp01(c.Occupancy)), true
	}

	for tr := 0; tr < mapTermRows; tr++ {
		addr := fmt.Sprintf("%0*d", addrDigits, tr*2*colsHD)
		g.Put(x+2, y+1+tr, addr, th.Dim, false)
		for c := 0; c < colsHD; c++ {
			topCell := gridCells[(tr*2)*colsHD+c]
			botCell := gridCells[(tr*2+1)*colsHD+c]
			if th.Mono {
				occ := (topCell.Occupancy + botCell.Occupancy) / 2.0
				frag := max(topCell.FragRatio, botCell.FragRatio)
				ch := '·'
				switch {
				case topCell.Live || botCell.Live:
					ch = '◈'
				case occ < 0.04:
					ch = '·'
				case frag >= 0.45:
					ch = '▓'
				case occ >= 0.75:
					ch = '█'
				case occ >= 0.40:
					ch = '▒'
				default:
					ch = '░'
				}
				g.PutRune(gridX+c, y+1+tr, ch, th.Text, false)
				continue
			}
			topCol, topOcc := colorForCell(topCell)
			botCol, botOcc := colorForCell(botCell)
			switch {
			case !topOcc && !botOcc:
				// Free space: transparent terminal background with subtle boundary dots (v3 style)
				g.PutRune(gridX+c, y+1+tr, '·', th.Div, false)
			case topOcc && !botOcc:
				g.PutRune(gridX+c, y+1+tr, '▀', topCol, false)
			case !topOcc && botOcc:
				g.PutRune(gridX+c, y+1+tr, '▄', botCol, false)
			default:
				if topCol == botCol {
					g.PutRune(gridX+c, y+1+tr, '█', topCol, false)
				} else {
					g.PutRuneBg(gridX+c, y+1+tr, '▀', topCol, botCol, false)
				}
			}
		}
	}

	// Compact legend line (free = · on transparent bg, filled = luminance ramp)
	ly := y + h - 4
	if ly > y+mapTermRows {
		lx := x + 2
		g.Put(lx, ly, "Fill:", th.Dim, false)
		g.PutRune(lx+6, ly, '·', th.Div, false)
		for k := 1; k <= 4; k++ {
			step := Lerp(th.Bg, th.DiskOK, 0.35+0.65*(float64(k)/4.0))
			g.PutRune(lx+6+k*2, ly, '█', step, false)
		}
		cx := lx + 18
		if cx+14 < x+w-1 {
			g.PutRune(cx, ly, '█', th.DiskOK, false)
			g.Put(cx+2, ly, "Contiguous", th.Dim, false)
			cx += 14
		}
		if cx+14 < x+w-1 {
			g.PutRune(cx, ly, '█', th.DiskFrag, false)
			g.Put(cx+2, ly, "Fragmented", th.Dim, false)
			cx += 14
		}
		if cx+11 < x+w-1 {
			g.PutRune(cx, ly, '█', th.DiskLive, false)
			g.Put(cx+2, ly, "Live I/O", th.Dim, false)
		}
	}

	// Metric line 1: Used, Frags, Avg/Max extent
	my1 := y + h - 3
	usedPct := 0.0
	if snap.Volume.TotalBytes > 0 {
		usedPct = float64(snap.Volume.UsedBytes) / float64(snap.Volume.TotalBytes) * 100.0
	}
	usedStr := fmt.Sprintf("%s / %s (%.0f%%)", FormatBytesShort(snap.Volume.UsedBytes), FormatBytesShort(snap.Volume.TotalBytes), usedPct)
	fragStr := fmt.Sprintf("%s (%.1f%%)", FormatIntSpaces(snap.TotalFragments), snap.FragmentedPct)
	extStr := fmt.Sprintf("%s · Max %s", FormatBytesShort(snap.AvgExtentBytes), FormatBytesShort(snap.LargestExtentBytes))

	px := x + 2
	g.Put(px, my1, "Used ", th.Dim, false)
	px += 5
	g.PutTrunc(px, my1, x+w-2-px, usedStr, th.Text, true)
	px += len([]rune(usedStr))
	if w >= 86 && px+10 < x+w-30 {
		px++
		DrawGradientBar(g, px, my1, 8, usedPct/100.0, th)
		px += 8
	}
	if px+10 < x+w-2 {
		g.Put(px, my1, " │ Frags ", th.Dim, false)
		px += 9
		fragCol := th.DiskOK
		if snap.FragmentedPct >= 5.0 {
			fragCol = th.DiskFrag
		}
		g.PutTrunc(px, my1, x+w-2-px, fragStr, fragCol, false)
		px += len([]rune(fragStr))
	}
	if px+10 < x+w-2 && snap.AvgExtentBytes > 0 {
		g.Put(px, my1, " │ Avg ", th.Dim, false)
		px += 7
		g.PutTrunc(px, my1, x+w-2-px, extStr, th.Subtext, false)
	}

	// Metric line 2: Block granularity, Zoom, Read/Write throughput
	my2 := y + h - 2
	zoom := snap.Zoom
	if zoom < 1 {
		zoom = 1
	}
	perBlock := uint64(0)
	if snap.Volume.TotalBytes > 0 && totalGridCells > 0 {
		perBlock = (snap.Volume.TotalBytes / uint64(zoom)) / uint64(totalGridCells)
	}
	infoPrefix := fmt.Sprintf("1 blk=%s · %dx", FormatBytesShort(perBlock), zoom)
	if snap.ScannedBytes > 0 {
		infoPrefix += fmt.Sprintf(" · Mapped %s (%s f)", FormatBytesShort(snap.ScannedBytes), FormatIntSpaces(snap.TotalFiles))
	} else {
		infoPrefix += fmt.Sprintf(" · %d sq", totalGridCells)
	}
	px = x + 2
	g.PutTrunc(px, my2, x+w-2-px, infoPrefix, th.Dim, false)
	px += len([]rune(infoPrefix))
	if px+24 < x+w-2 {
		g.Put(px, my2, " · Read ", th.Dim, false)
		px += 8
		rStr := fmt.Sprintf("%.1f MB/s", io.ReadMBs)
		g.Put(px, my2, rStr, th.DiskOK, false)
		px += len(rStr)
		if px+16 < x+w-2 {
			g.Put(px, my2, " · Write ", th.Dim, false)
			px += 9
			wStr := fmt.Sprintf("%.1f MB/s", io.WriteMBs)
			wCol := th.Subtext
			if io.WriteMBs >= 5.0 {
				wCol = th.DiskFrag
			}
			g.PutTrunc(px, my2, x+w-2-px, wStr, wCol, false)
		}
	}
}

func drawTopFragsTable(g *Grid, x, y, w, h int, snap disk.FragSnapshot, th Theme) {
	innerW := w - 2
	g.PutTrunc(x+2, y+1, innerW-2, fmt.Sprintf("%6s  %6s  %s", "FRAGS", "SIZE", "FILE PATH (read-only · F3 to return)"), th.Dim, false)
	g.Put(x+2, y+2, strings.Repeat("─", innerW-2), th.Div, false)

	maxRows := h - 5
	if maxRows < 1 {
		maxRows = 1
	}
	if len(snap.TopFragmented) == 0 {
		msg := "No multi-extent fragmented files detected in scanned scope."
		if snap.Scanning {
			msg = "Scanning physical extents via " + snap.Source + "…"
		}
		g.PutTrunc(x+2, y+4, innerW-2, msg, th.Subtext, false)
	} else {
		pathW := innerW - 18
		if pathW < 10 {
			pathW = 10
		}
		for i := 0; i < maxRows && i < len(snap.TopFragmented); i++ {
			fi := snap.TopFragmented[i]
			ry := y + 3 + i
			fStr := fmt.Sprintf("%6d", fi.Fragments)
			sStr := fmt.Sprintf("%6s", FormatBytesShort(fi.SizeBytes))
			pStr := shortenPathLeft(fi.Path, pathW)
			fCol := th.DiskFrag
			if fi.Fragments < 8 {
				fCol = th.Subtext
			}
			g.Put(x+2, ry, fStr, fCol, fi.Fragments >= 16)
			g.Put(x+10, ry, sStr, th.Subtext, false)
			g.PutTrunc(x+18, ry, pathW, pStr, th.Text, false)
		}
	}

	footer := fmt.Sprintf("Scanned %s files · %s fragmented · Scope: %s",
		FormatIntSpaces(snap.TotalFiles),
		FormatIntSpaces(snap.FragmentedFiles),
		snap.ScanRoot)
	g.PutTrunc(x+2, y+h-2, innerW-2, footer, th.Dim, false)
}

func shortenPathLeft(p string, maxCols int) string {
	rs := []rune(p)
	if len(rs) <= maxCols {
		return p
	}
	if maxCols <= 2 {
		return TruncateRunes(p, maxCols)
	}
	return "…" + string(rs[len(rs)-(maxCols-1):])
}

func resampleDiskCells(src []disk.CellSummary, target int) []disk.CellSummary {
	out := make([]disk.CellSummary, target)
	if len(src) == 0 || target <= 0 {
		return out
	}
	if len(src) == target {
		copy(out, src)
		return out
	}
	ratio := float64(len(src)) / float64(target)
	for i := 0; i < target; i++ {
		lo := int(math.Floor(float64(i) * ratio))
		hi := int(math.Ceil(float64(i+1) * ratio))
		if hi <= lo {
			hi = lo + 1
		}
		if hi > len(src) {
			hi = len(src)
		}
		var maxOcc, sumFrag float64
		var occCnt int
		var live bool
		for j := lo; j < hi; j++ {
			if src[j].Occupancy > maxOcc {
				maxOcc = src[j].Occupancy
			}
			if src[j].Occupancy > 0 {
				sumFrag += src[j].FragRatio
				occCnt++
			}
			if src[j].Live {
				live = true
			}
		}
		fr := 0.0
		if occCnt > 0 {
			fr = sumFrag / float64(occCnt)
		}
		out[i] = CellSummaryMax(maxOcc, fr, live)
	}
	return out
}

func CellSummaryMax(occ, frag float64, live bool) disk.CellSummary {
	return disk.CellSummary{Occupancy: occ, FragRatio: frag, Live: live}
}

// DrawDiskSelectorOverlay draws the F2 volume picker modal.
func DrawDiskSelectorOverlay(g *Grid, vols []disk.Volume, selected int, th Theme) {
	bw := min(68, g.W-6)
	bh := min(len(vols)+6, g.H-6)
	if bw < 30 || bh < 7 {
		return
	}
	bx := (g.W - bw) / 2
	by := (g.H - bh) / 2

	g.FillBg(bx, by, bw, bh, th.Text, th.Bg)
	g.Box(bx, by, bw, bh, "select disk volume (F2)", "Enter · Esc", th.Hi, th.Text, th.Subtext)

	maxRows := bh - 4
	for i := 0; i < len(vols) && i < maxRows; i++ {
		v := vols[i]
		ry := by + 2 + i
		pct := 0.0
		if v.TotalBytes > 0 {
			pct = float64(v.UsedBytes) / float64(v.TotalBytes) * 100.0
		}
		line := fmt.Sprintf(" %-18s %-8s %-10s %5s/%-5s (%2.0f%%)",
			TruncateRunes(v.Device, 18),
			TruncateRunes(v.FSType, 8),
			TruncateRunes(v.MountPoint, 10),
			FormatBytesShort(v.UsedBytes),
			FormatBytesShort(v.TotalBytes),
			pct,
		)
		if i == selected {
			g.FillBg(bx+1, ry, bw-2, 1, th.Text, th.SelBg)
			g.PutTruncBg(bx+2, ry, bw-4, line, th.Hi, th.SelBg, true)
		} else {
			g.PutTrunc(bx+2, ry, bw-4, line, th.Text, false)
		}
	}
	g.PutTrunc(bx+2, by+bh-2, bw-4, "Read-only inspection · ↑/↓ select · Enter apply · Esc close", th.Dim, false)
}

// DrawHelpOverlay draws the F1 keybindings and read-only guarantee modal.
func DrawHelpOverlay(g *Grid, th Theme) {
	lines := []struct{ k, d string }{
		{"v", "Toggle RAM view: mini-square map ↔ half-block donut"},
		{"w", "Toggle CPU/GPU view: silicon transistor cascade ↔ Braille wave"},
		{"F2 / d", "Switch monitored disk volume"},
		{"F3 / m", "Toggle Disk Map ↔ Top Fragmented Files table"},
		{"F5 / s", "Cycle process sort: ↓ MEM → ↓ CPU → ↑ PID"},
		{"F6 / g", "Toggle semantic Groups ↔ individual PIDs"},
		{"+ / -", "Zoom disk fragmentation map (1x / 2x / 4x / 8x)"},
		{"↑ / ↓ / j / k", "Scroll process list"},
		{"F1 / ?", "Toggle this help panel"},
		{"F10 / q", "Quit syswatch"},
	}
	bw := min(66, g.W-4)
	bh := min(len(lines)+6, g.H-4)
	if bw < 36 || bh < 8 {
		return
	}
	bx := (g.W - bw) / 2
	by := (g.H - bh) / 2

	g.FillBg(bx, by, bw, bh, th.Text, th.Bg)
	g.Box(bx, by, bw, bh, "syswatch help · read-only dashboard", "Esc / F1", th.Hi, th.Text, th.Subtext)

	for i, item := range lines {
		ry := by + 2 + i
		if ry >= by+bh-2 {
			break
		}
		g.PutBg(bx+3, ry, fmt.Sprintf("%-14s", item.k), th.Hi, th.Bg, true)
		g.PutTruncBg(bx+18, ry, bw-20, item.d, th.Text, th.Bg, false)
	}
	g.PutTruncBg(bx+3, by+bh-2, bw-6, "Strictly read-only: never kills processes or modifies files.", th.DiskOK, th.Bg, false)
}
