package ui

import (
	"fmt"
	"strings"
)

// ProcRow represents a rendered entry in the bottom-left process/group table.
type ProcRow struct {
	PID      int
	Name     string
	MemBytes uint64
	CPUPct   float64
	Count    int
	Color    RGB
	Colored  bool
}

// DrawProcPanel draws the bottom-left btop-style process panel color-linked 1:1 to the RAM visual.
func DrawProcPanel(
	g *Grid,
	x, y, w, h int,
	rows []ProcRow,
	selected, scroll int,
	totalProcs, totalThreads int,
	sortLabel string,
	groupMode bool,
	otherBytes uint64,
	otherCount int,
	th Theme,
) {
	modeTag := "PID"
	if groupMode {
		modeTag = "GRP"
	}
	rightTitle := fmt.Sprintf("%s · %s · %d", sortLabel, modeTag, totalProcs)
	g.Box(x, y, w, h, "proc", rightTitle, th.Border, th.Text, th.Subtext)

	innerW := w - 2
	if innerW < 20 || h < 6 {
		return
	}

	// Column layout adapts to left panel width:
	// [x+2]='●', [x+4..x+10]=7-char PID/CNT, [x+12..]=NAME, +1+MEM(5)+1+CPU%(5)+1(pad)
	const (
		idX   = 4
		idW   = 7
		nameX = idX + idW + 1 // x+12
	)
	nameW := innerW - 24
	if nameW < 8 {
		nameW = 8
	}

	idHdr := "PID"
	nameHdr := "PROCESS"
	if groupMode {
		idHdr = "CNT/PID"
		nameHdr = "GROUP"
	}
	g.Put(x+idX, y+1, fmt.Sprintf("%*s", idW, idHdr), th.Dim, false)
	g.PutTrunc(x+nameX, y+1, nameW, nameHdr, th.Dim, false)
	g.Put(x+nameX+nameW+1, y+1, fmt.Sprintf("%5s", "MEM"), th.Dim, false)
	if x+nameX+nameW+12 <= x+w-1 {
		g.Put(x+nameX+nameW+7, y+1, fmt.Sprintf("%5s", "CPU%"), th.Dim, false)
	}
	g.Put(x+2, y+2, strings.Repeat("─", innerW-2), th.Div, false)

	maxRows := h - 5
	if maxRows < 1 {
		maxRows = 1
	}

	if scroll < 0 {
		scroll = 0
	}
	if selected < scroll {
		scroll = selected
	}
	if selected >= scroll+maxRows {
		scroll = selected - maxRows + 1
	}
	if scroll > len(rows)-maxRows && len(rows) > maxRows {
		scroll = len(rows) - maxRows
	}
	if scroll < 0 {
		scroll = 0
	}

	for i := 0; i < maxRows; i++ {
		idx := scroll + i
		if idx >= len(rows) {
			break
		}
		row := rows[idx]
		ry := y + 3 + i
		isSel := idx == selected

		rowCol := th.Subtext
		if row.Colored {
			rowCol = row.Color
		}

		if isSel {
			g.FillBg(x+1, ry, innerW, 1, th.Text, th.SelBg)
		}

		// Dot colored 1:1 with RAM visual
		dotCol := rowCol
		if !row.Colored {
			dotCol = th.Dim
		}
		if isSel {
			g.PutBg(x+2, ry, "●", dotCol, th.SelBg, true)
		} else {
			g.Put(x+2, ry, "●", dotCol, row.Colored)
		}

		idStr := fmt.Sprintf("%*d", idW, row.PID)
		if groupMode {
			if row.Count > 1 {
				idStr = fmt.Sprintf("%*dx", idW-1, row.Count)
			} else {
				idStr = fmt.Sprintf("%*d", idW, row.PID)
			}
		}
		if len(idStr) > idW {
			idStr = idStr[len(idStr)-idW:]
		}
		nameStr := fmt.Sprintf("%-*s", nameW, TruncateRunes(row.Name, nameW))
		memStr := fmt.Sprintf("%5s", FormatBytesShort(row.MemBytes))
		cpuStr := fmt.Sprintf("%4.1f%%", row.CPUPct)
		if row.CPUPct >= 100 {
			cpuStr = fmt.Sprintf("%4.0f%%", row.CPUPct)
		}

		idCol := th.Dim
		memCol := rowCol
		cpuCol := th.Dim
		if row.CPUPct >= 20 {
			cpuCol = th.Subtext
		}
		if isSel {
			idCol = th.Subtext
			memCol = th.Text
			g.PutBg(x+idX, ry, idStr, idCol, th.SelBg, false)
			g.PutTruncBg(x+nameX, ry, nameW, nameStr, rowCol, th.SelBg, true)
			g.PutBg(x+nameX+nameW+1, ry, memStr, memCol, th.SelBg, true)
			if x+nameX+nameW+7+len(cpuStr) <= x+w-1 {
				g.PutBg(x+nameX+nameW+7, ry, cpuStr, cpuCol, th.SelBg, false)
			}
		} else {
			g.Put(x+idX, ry, idStr, idCol, false)
			g.PutTrunc(x+nameX, ry, nameW, nameStr, rowCol, false)
			g.Put(x+nameX+nameW+1, ry, memStr, memCol, false)
			if x+nameX+nameW+7+len(cpuStr) <= x+w-1 {
				g.Put(x+nameX+nameW+7, ry, cpuStr, cpuCol, false)
			}
		}
	}

	// Footer summary inside proc box
	fy := y + h - 2
	var summary string
	if otherCount > 0 {
		summary = fmt.Sprintf("● Other (%d) %s · Thr %d", otherCount, FormatBytesShort(otherBytes), totalThreads)
	} else {
		summary = fmt.Sprintf("Procs %d · Threads %d", totalProcs, totalThreads)
	}
	g.PutTrunc(x+2, fy, innerW-2, summary, th.Dim, false)
}
