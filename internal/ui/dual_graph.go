package ui

import (
	"math"
	"strings"
)

func brailleRune(dots [4][2]bool) rune {
	code := rune(0x2800)
	if dots[0][0] {
		code |= 0x01
	}
	if dots[1][0] {
		code |= 0x02
	}
	if dots[2][0] {
		code |= 0x04
	}
	if dots[3][0] {
		code |= 0x40
	}
	if dots[0][1] {
		code |= 0x08
	}
	if dots[1][1] {
		code |= 0x10
	}
	if dots[2][1] {
		code |= 0x20
	}
	if dots[3][1] {
		code |= 0x80
	}
	return code
}

func resampleValues(arr []float64, n int) []float64 {
	out := make([]float64, n)
	if len(arr) == 0 || n <= 0 {
		return out
	}
	if len(arr) == 1 {
		for i := range out {
			out[i] = arr[0]
		}
		return out
	}
	// Right-align live history when fewer samples than n exist
	if len(arr) < n {
		offset := n - len(arr)
		copy(out[offset:], arr)
		return out
	}
	for i := 0; i < n; i++ {
		idx := float64(i) * float64(len(arr)-1) / float64(max(1, n-1))
		lo := int(idx)
		hi := lo + 1
		if hi >= len(arr) {
			hi = len(arr) - 1
		}
		f := idx - float64(lo)
		out[i] = arr[lo]*(1-f) + arr[hi]*f
	}
	return out
}

// DrawMirroredBraille draws the mirrored CPU ↑ (soft teal ramp) / GPU ↓ (soft mauve ramp)
// Braille waveform hugging the RAM visual on the left.
func DrawMirroredBraille(g *Grid, plotX, oy, plotW, halfH int, cpuVals, gpuVals []float64, th Theme) {
	if plotW <= 0 || halfH <= 0 {
		return
	}
	axisY := oy + halfH
	samples := plotW * 2

	cPts := resampleValues(cpuVals, samples)
	gPts := resampleValues(gpuVals, samples)

	g.Put(plotX, axisY, strings.Repeat("─", plotW), th.Div, false)

	maxDots := halfH * 4
	for col := 0; col < plotW; col++ {
		// Upper half: CPU growing upward from axisY
		for r := 0; r < halfH; r++ {
			rowBotDot := (halfH - 1 - r) * 4
			var dots [4][2]bool
			anyDot := false
			for subC := 0; subC < 2; subC++ {
				v := clamp01(cPts[col*2+subC])
				valDots := int(math.Round(v * float64(maxDots)))
				for dr := 0; dr < 4; dr++ {
					dotH := rowBotDot + (3 - dr) + 1
					if valDots >= dotH {
						dots[dr][subC] = true
						anyDot = true
					}
				}
			}
			if anyDot {
				heightT := (float64(halfH) - 0.5 - float64(r)) / float64(halfH)
				g.PutRune(plotX+col, oy+r, brailleRune(dots), Lerp(th.CPULo, th.CPUHi, heightT), false)
			}
		}

		// Lower half: GPU growing downward from axisY
		for r := 0; r < halfH; r++ {
			rowTopDot := r * 4
			var dots [4][2]bool
			anyDot := false
			for subC := 0; subC < 2; subC++ {
				v := clamp01(gPts[col*2+subC])
				valDots := int(math.Round(v * float64(maxDots)))
				for dr := 0; dr < 4; dr++ {
					dotD := rowTopDot + dr + 1
					if valDots >= dotD {
						dots[dr][subC] = true
						anyDot = true
					}
				}
			}
			if anyDot {
				depthT := (float64(r) + 0.5) / float64(halfH)
				g.PutRune(plotX+col, axisY+1+r, brailleRune(dots), Lerp(th.GPULo, th.GPUHi, depthT), false)
			}
		}
	}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
