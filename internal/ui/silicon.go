package ui

import (
	"math"
	"math/rand"
	"strings"
)

// GraphMode selects between the simulated silicon transistor cascade die and the mirrored Braille waveform.
type GraphMode int

const (
	GraphSilicon GraphMode = iota
	GraphWave
)

func (m GraphMode) String() string {
	if m == GraphWave {
		return "wave"
	}
	return "silicon"
}

// BarColor evaluates the calm 3-stop gradient from pale yellow-green -> pale mint -> pale sky-blue.
func (th Theme) BarColor(t float64) RGB {
	t = clamp01(t)
	if t <= 0.5 {
		return Lerp(th.BarStart, th.BarMid, t*2.0)
	}
	return Lerp(th.BarMid, th.BarEnd, (t-0.5)*2.0)
}

// DrawGradientBar renders a sleek progress/loading bar with a smooth pale yellow-green -> pale blue gradient.
func DrawGradientBar(g *Grid, x, y, width int, ratio float64, th Theme) {
	if width <= 0 {
		return
	}
	ratio = clamp01(ratio)
	exact := ratio * float64(width)
	full := int(math.Floor(exact))
	frac := exact - float64(full)

	for i := 0; i < width; i++ {
		t := 0.5
		if width > 1 {
			t = float64(i) / float64(width-1)
		}
		col := th.BarColor(t)
		switch {
		case i < full:
			g.PutRune(x+i, y, '█', col, false)
		case i == full && frac >= 0.45 && full < width:
			g.PutRune(x+i, y, '▌', col, false)
		default:
			g.PutRune(x+i, y, '░', th.Surface, false)
		}
	}
}

// SiliconField simulates transistor switching cascades across a CPU die (per-core zones + L3 cache strip)
// and a GPU shader array, driven by live CPU per-core and GPU utilization telemetry.
type SiliconField struct {
	subW, subH int
	cpuE       []float32
	cpuNext    []float32
	gpuE       []float32
	gpuNext    []float32
	rng        *rand.Rand
	tick       int
	lastCores  int
}

// NewSiliconField creates a deterministic-seeded silicon cascade simulator.
func NewSiliconField() *SiliconField {
	return &SiliconField{
		rng: rand.New(rand.NewSource(42)),
	}
}

func (s *SiliconField) ensureSize(subW, subH int) {
	if subW < 8 {
		subW = 8
	}
	if subH < 8 {
		subH = 8
	}
	if s.subW == subW && s.subH == subH && len(s.cpuE) == subW*subH {
		return
	}
	s.subW = subW
	s.subH = subH
	n := subW * subH
	s.cpuE = make([]float32, n)
	s.cpuNext = make([]float32, n)
	s.gpuE = make([]float32, n)
	s.gpuNext = make([]float32, n)
}

// Step advances the transistor cascade physics by one animation frame (~85ms).
// Idle cores remain dark silicon; busy cores ignite synchronized sparks that cascade
// through local pipeline tracks and occasionally hop across the bus to the L3 cache strip.
func (s *SiliconField) Step(plotW, halfH int, perCorePct []float64, cpuPct, gpuPct float64, numCores int) {
	subW := plotW * 2
	subH := halfH * 4
	s.ensureSize(subW, subH)
	s.tick++

	w, h := s.subW, s.subH
	if numCores <= 0 {
		numCores = max(4, len(perCorePct))
	}
	s.lastCores = numCores

	// Build per-zone utilization array
	zones := make([]float64, numCores)
	if len(perCorePct) == numCores {
		copy(zones, perCorePct)
	} else {
		// Distribute aggregate CPU % unevenly (dark silicon + hot worker cores) when per-core stats aren't exposed
		for i := 0; i < numCores; i++ {
			phase := 0.5 + 0.5*math.Sin(float64(s.tick)*0.07+float64(i)*1.35)
			zones[i] = clamp01((cpuPct/100.0)*(0.35+1.15*phase)) * 100.0
		}
	}

	// Reserve rightmost ~14% of CPU die width for the L3 Cache strip
	l3Start := int(float64(w) * 0.86)
	if l3Start < 8 {
		l3Start = w
	}

	// 1) CPU Die: smooth phosphor decay + causal cascade propagation
	clear(s.cpuNext)
	for y := 0; y < h; y++ {
		rowOff := y * w
		for x := 0; x < w; x++ {
			e := s.cpuE[rowOff+x]
			if e < 0.04 {
				continue
			}
			// Phosphor decay
			decayed := e * 0.67
			if decayed > s.cpuNext[rowOff+x] {
				s.cpuNext[rowOff+x] = decayed
			}
			// Causal cascade propagation: active gates fire neighboring gates along pipeline + local ripple
			if e >= 0.34 && x < l3Start {
				prop := e * 0.74
				// Forward pipeline direction (stronger probability left -> right)
				if x+1 < l3Start && s.rng.Float32() < 0.68 {
					if prop > s.cpuNext[rowOff+x+1] {
						s.cpuNext[rowOff+x+1] = prop
					}
				}
				// Slight backward / lateral ripple for organic wave bloom
				if x-1 >= 0 && s.rng.Float32() < 0.24 {
					if prop*0.85 > s.cpuNext[rowOff+x-1] {
						s.cpuNext[rowOff+x-1] = prop * 0.85
					}
				}
				if y-1 >= 0 && s.rng.Float32() < 0.42 {
					if prop*0.88 > s.cpuNext[(y-1)*w+x] {
						s.cpuNext[(y-1)*w+x] = prop * 0.88
					}
				}
				if y+1 < h && s.rng.Float32() < 0.42 {
					if prop*0.88 > s.cpuNext[(y+1)*w+x] {
						s.cpuNext[(y+1)*w+x] = prop * 0.88
					}
				}
			}
		}
	}
	s.cpuE, s.cpuNext = s.cpuNext, s.cpuE

	// 2) Inject real-load-driven clock-edge sparks into each core zone
	coreCols := numCores
	coreRows := 1
	if numCores >= 8 && h >= 12 {
		coreRows = 2
		coreCols = (numCores + 1) / 2
	}
	zoneW := float64(l3Start) / float64(max(1, coreCols))
	zoneH := float64(h) / float64(coreRows)

	for c := 0; c < numCores; c++ {
		load := clamp01(zones[c] / 100.0)
		// Dark silicon: very idle cores rarely ignite
		if load < 0.03 && s.rng.Float64() > 0.04 {
			continue
		}
		zc := c % coreCols
		zr := c / coreCols
		if zr >= coreRows {
			zr = coreRows - 1
		}
		x0 := int(float64(zc) * zoneW)
		x1 := int(float64(zc+1) * zoneW)
		if x1 > l3Start {
			x1 = l3Start
		}
		y0 := int(float64(zr) * zoneH)
		y1 := int(float64(zr+1) * zoneH)
		if y1 > h {
			y1 = h
		}
		if x1 <= x0 || y1 <= y0 {
			continue
		}

		// Spawn count proportional to real core utilization
		areaScale := math.Max(1.0, float64((x1-x0)*(y1-y0))/48.0)
		expected := load * load * 2.2 * areaScale
		if load > 0.04 && expected < 0.15 {
			expected = 0.15
		}
		spawns := int(expected)
		if s.rng.Float64() < (expected - float64(spawns)) {
			spawns++
		}
		for k := 0; k < spawns; k++ {
			sx := x0 + s.rng.Intn(x1-x0)
			sy := y0 + s.rng.Intn(y1-y0)
			val := float32(0.72 + 0.28*load)
			s.cpuE[sy*w+sx] = val
			// Seed a tiny 2-node ignition cluster so cascades feel crisp
			if sx+1 < x1 {
				s.cpuE[sy*w+sx+1] = val * 0.85
			}
		}
	}

	// 3) L3 Cache strip: pinpoint single-row cache-line flashes triggered by bus traffic
	if l3Start < w {
		l3Load := clamp01(cpuPct / 100.0)
		flashes := int(l3Load * 3.0)
		if s.rng.Float64() < (l3Load*3.0 - float64(flashes)) {
			flashes++
		}
		for k := 0; k < flashes; k++ {
			ry := s.rng.Intn(h)
			lineLen := 3 + s.rng.Intn(max(2, w-l3Start-1))
			startX := l3Start + 1
			if startX < w {
				for dx := 0; dx < lineLen && startX+dx < w; dx++ {
					s.cpuE[ry*w+startX+dx] = float32(0.65 + 0.30*l3Load)
				}
			}
		}
	}

	// 4) GPU Shader Die: parallel SIMD wavefront cascades in lower half
	clear(s.gpuNext)
	for y := 0; y < h; y++ {
		rowOff := y * w
		for x := 0; x < w; x++ {
			e := s.gpuE[rowOff+x]
			if e < 0.04 {
				continue
			}
			decayed := e * 0.70
			if decayed > s.gpuNext[rowOff+x] {
				s.gpuNext[rowOff+x] = decayed
			}
			if e >= 0.36 {
				prop := e * 0.76
				// GPU SIMD waves march strongly across parallel lanes (left->right)
				if x+1 < w && s.rng.Float32() < 0.78 {
					if prop > s.gpuNext[rowOff+x+1] {
						s.gpuNext[rowOff+x+1] = prop
					}
				}
				if y+1 < h && s.rng.Float32() < 0.30 {
					if prop*0.85 > s.gpuNext[(y+1)*w+x] {
						s.gpuNext[(y+1)*w+x] = prop * 0.85
					}
				}
				if y-1 >= 0 && s.rng.Float32() < 0.30 {
					if prop*0.85 > s.gpuNext[(y-1)*w+x] {
						s.gpuNext[(y-1)*w+x] = prop * 0.85
					}
				}
			}
		}
	}
	s.gpuE, s.gpuNext = s.gpuNext, s.gpuE

	gLoad := clamp01(gpuPct / 100.0)
	if gLoad >= 0.02 {
		// Launch synchronized parallel shader bursts (vertical 2-4 row SIMD stripes)
		areaScale := math.Max(1.0, float64(w*h)/240.0)
		expected := gLoad * 2.4 * areaScale
		bursts := int(expected)
		if s.rng.Float64() < (expected - float64(bursts)) {
			bursts++
		}
		for k := 0; k < bursts; k++ {
			sx := s.rng.Intn(max(1, w-2))
			sy := s.rng.Intn(h)
			stripeH := 2 + s.rng.Intn(3)
			val := float32(0.70 + 0.30*gLoad)
			for dy := 0; dy < stripeH && sy+dy < h; dy++ {
				s.gpuE[(sy+dy)*w+sx] = val
			}
		}
	}
}

// Draw renders the silicon transistor cascade field into the top panel's mirrored area.
func (s *SiliconField) Draw(g *Grid, plotX, oy, plotW, halfH int, th Theme) {
	if plotW <= 0 || halfH <= 0 {
		return
	}
	s.ensureSize(plotW*2, halfH*4)

	axisY := oy + halfH
	g.Put(plotX, axisY, strings.Repeat("─", plotW), th.Div, false)

	// Subtle L3 cache boundary marker on center bus line
	l3Col := int(float64(plotW) * 0.86)
	if l3Col > 8 && l3Col < plotW-4 {
		g.Put(plotX+l3Col, axisY, "┴", th.Div, false)
		g.Put(plotX+l3Col+2, axisY, "L3", th.Dim, false)
	}

	w := s.subW

	// Upper half: CPU Die (calm teal cascade with crisp bright spark tips)
	for col := 0; col < plotW; col++ {
		for r := 0; r < halfH; r++ {
			var dots [4][2]bool
			var peak float32
			anyDot := false
			for dr := 0; dr < 4; dr++ {
				sy := r*4 + dr
				for dc := 0; dc < 2; dc++ {
					sx := col*2 + dc
					e := s.cpuE[sy*w+sx]
					if e >= 0.16 {
						dots[dr][dc] = true
						anyDot = true
						if e > peak {
							peak = e
						}
					}
				}
			}
			if !anyDot {
				// Subtle dark-silicon lattice dot on transparent bg
				if col == l3Col {
					g.PutRune(plotX+col, oy+r, '┆', th.Div, false)
				} else if col%2 == 0 {
					g.PutRune(plotX+col, oy+r, '·', th.Div, false)
				}
				continue
			}
			var fg RGB
			if peak > 0.82 {
				fg = Lerp(th.CPUHi, th.Text, float64(peak-0.82)/0.18*0.45)
			} else {
				fg = Lerp(th.CPULo, th.CPUHi, float64(peak)/0.82)
			}
			g.PutRune(plotX+col, oy+r, brailleRune(dots), fg, peak > 0.88)
		}
	}

	// Lower half: GPU Shader Die (calm mauve SIMD cascades)
	for col := 0; col < plotW; col++ {
		for r := 0; r < halfH; r++ {
			var dots [4][2]bool
			var peak float32
			anyDot := false
			for dr := 0; dr < 4; dr++ {
				sy := r*4 + dr
				for dc := 0; dc < 2; dc++ {
					sx := col*2 + dc
					e := s.gpuE[sy*w+sx]
					if e >= 0.16 {
						dots[dr][dc] = true
						anyDot = true
						if e > peak {
							peak = e
						}
					}
				}
			}
			if !anyDot {
				if col%2 == 0 {
					g.PutRune(plotX+col, axisY+1+r, '·', th.Div, false)
				}
				continue
			}
			var fg RGB
			if peak > 0.82 {
				fg = Lerp(th.GPUHi, th.Text, float64(peak-0.82)/0.18*0.40)
			} else {
				fg = Lerp(th.GPULo, th.GPUHi, float64(peak)/0.82)
			}
			g.PutRune(plotX+col, axisY+1+r, brailleRune(dots), fg, peak > 0.88)
		}
	}
}
