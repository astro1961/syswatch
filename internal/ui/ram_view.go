package ui

import (
	"fmt"
	"math"
)

// RAMViewMode selects between the default 1:1 mini-square RAM map and the classic half-block donut.
type RAMViewMode int

const (
	RAMViewMap RAMViewMode = iota
	RAMViewDonut
)

func (m RAMViewMode) String() string {
	if m == RAMViewDonut {
		return "donut"
	}
	return "map"
}

// RAMSlice represents one proportional memory allocation segment colored 1:1 with the proc list.
type RAMSlice struct {
	Bytes uint64
	Color RGB
}

// DrawRAMMap draws a high-density 1:1 mini-square RAM allocation matrix using half-blocks (▀).
// Each terminal cell encodes two square RAM blocks vertically (top=fg, bottom=bg).
// A compact RAM header line sits on oy, followed by (termRows) rows of mini-squares on oy+1..oy+termRows.
func DrawRAMMap(g *Grid, ox, oy, cols, termRows int, slices []RAMSlice, totalBytes uint64, usedPct float64, fragPct float64, hasFrag bool, th Theme) {
	if cols < 4 || termRows < 2 {
		return
	}

	// Header row directly above the RAM square grid (aligns horizontally with CPU header)
	hdr := fmt.Sprintf("RAM %2.0f%%", usedPct)
	g.Put(ox, oy, hdr, th.Text, true)
	if hasFrag {
		fragCol := th.DiskOK
		if fragPct >= 25 {
			fragCol = th.DiskFrag
		}
		fragStr := fmt.Sprintf("Frag %.0f%%", fragPct)
		fx := ox + cols - len([]rune(fragStr))
		if fx > ox+len([]rune(hdr))+1 {
			g.Put(fx, oy, fragStr, fragCol, false)
		}
	}

	subRows := termRows * 2
	totalCells := cols * subRows
	if totalCells <= 0 {
		return
	}

	// Fill linear mini-square buffer proportionally to process slices + cache (free stays hasColor=false)
	colors := make([]RGB, totalCells)
	used := make([]bool, totalCells)

	denom := float64(totalBytes)
	var sliceSum uint64
	for _, sl := range slices {
		sliceSum += sl.Bytes
	}
	if float64(sliceSum) > denom {
		denom = float64(sliceSum)
	}
	if denom <= 0 {
		denom = 1
	}

	cursor := 0
	for _, sl := range slices {
		if sl.Bytes == 0 || cursor >= totalCells {
			continue
		}
		nCells := int(math.Round(float64(sl.Bytes) / denom * float64(totalCells)))
		if nCells == 0 && sl.Bytes > 0 {
			nCells = 1 // ensure visible top processes get at least one colored square
		}
		for k := 0; k < nCells && cursor < totalCells; k++ {
			colors[cursor] = sl.Color
			used[cursor] = true
			cursor++
		}
	}

	// Render 2 vertical mini-squares per terminal row via ▀/▄/█; free space uses transparent terminal bg + subtle boundary dots
	for tr := 0; tr < termRows; tr++ {
		topRow := tr * 2
		botRow := topRow + 1
		for c := 0; c < cols; c++ {
			topIdx := topRow*cols + c
			botIdx := botRow*cols + c
			topUsed := used[topIdx]
			botUsed := used[botIdx]
			topCol := colors[topIdx]
			botCol := colors[botIdx]

			if th.Mono {
				ch := '·'
				if topUsed && botUsed {
					if topCol == th.CacheCol || botCol == th.CacheCol {
						ch = '▒'
					} else {
						ch = '█'
					}
				} else if topUsed {
					ch = '▀'
				} else if botUsed {
					ch = '▄'
				}
				g.PutRune(ox+c, oy+1+tr, ch, th.Text, false)
				continue
			}

			switch {
			case !topUsed && !botUsed:
				// Transparent background with delicate dot grid marking free space boundaries
				g.PutRune(ox+c, oy+1+tr, '·', th.Div, false)
			case topUsed && !botUsed:
				g.PutRune(ox+c, oy+1+tr, '▀', topCol, false)
			case !topUsed && botUsed:
				g.PutRune(ox+c, oy+1+tr, '▄', botCol, false)
			default:
				if topCol == botCol {
					g.PutRune(ox+c, oy+1+tr, '█', topCol, false)
				} else {
					g.PutRuneBg(ox+c, oy+1+tr, '▀', topCol, botCol, false)
				}
			}
		}
	}
}

// DrawRAMDonut draws the half-block colored RAM donut with circular halo clearance so it hugs the wave cleanly.
func DrawRAMDonut(g *Grid, ox, oy, width, rows int, slices []RAMSlice, totalBytes uint64, centerTop, centerBot string, th Theme) {
	if width < 8 || rows < 4 {
		return
	}

	// Include free space slice at the end of the ring
	ring := make([]RAMSlice, 0, len(slices)+1)
	var sum uint64
	for _, sl := range slices {
		if sl.Bytes > 0 {
			ring = append(ring, sl)
			sum += sl.Bytes
		}
	}
	if totalBytes > sum {
		ring = append(ring, RAMSlice{Bytes: totalBytes - sum, Color: th.Surface})
		sum = totalBytes
	}
	if sum == 0 {
		ring = append(ring, RAMSlice{Bytes: 1, Color: th.Surface})
		sum = 1
	}

	bounds := make([]float64, len(ring))
	acc := 0.0
	for i, sl := range ring {
		acc += float64(sl.Bytes) / float64(sum)
		bounds[i] = acc
	}

	dist := func(px, py float64) (float64, float64, float64) {
		x := ((px + 0.5) - float64(width)/2.0) / (float64(width) / 2.0)
		y := ((py + 0.5) - float64(rows)) / float64(rows)
		return math.Hypot(x, y), x, y
	}

	pick := func(px, py float64) (RGB, bool) {
		d, x, y := dist(px, py)
		if d > 1.0 || d < 0.57 {
			return RGB{}, false
		}
		t := math.Atan2(x, -y) / (2 * math.Pi)
		if t < 0 {
			t += 1.0
		}
		for i, b := range bounds {
			if t <= b {
				return ring[i].Color, true
			}
		}
		return ring[len(ring)-1].Color, true
	}

	// Clear a 1-cell circular halo so the donut sits crisply over the hugging Braille wave
	for r := 0; r < rows; r++ {
		for c := 0; c <= width; c++ {
			dMid, _, _ := dist(float64(c), float64(r*2)+0.5)
			if dMid <= 1.08 {
				g.PutRune(ox+c, oy+r, ' ', th.Text, false)
			}
		}
	}

	for r := 0; r < rows; r++ {
		for c := 0; c < width; c++ {
			topCol, hasTop := pick(float64(c), float64(r*2))
			botCol, hasBot := pick(float64(c), float64(r*2+1))
			switch {
			case hasTop && hasBot:
				if topCol == botCol {
					g.PutRune(ox+c, oy+r, '█', topCol, false)
				} else {
					g.PutRuneBg(ox+c, oy+r, '▀', topCol, botCol, false)
				}
			case hasTop:
				g.PutRune(ox+c, oy+r, '▀', topCol, false)
			case hasBot:
				g.PutRune(ox+c, oy+r, '▄', botCol, false)
			}
		}
	}

	midR := oy + rows/2
	ct := []rune(centerTop)
	cb := []rune(centerBot)
	g.Put(ox+(width-len(ct))/2, midR-1, centerTop, th.Text, true)
	g.Put(ox+(width-len(cb))/2, midR, centerBot, th.Subtext, false)
}
