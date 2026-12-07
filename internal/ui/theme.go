package ui

import (
	"bufio"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// RGB represents a 24-bit truecolor value.
type RGB struct {
	R, G, B uint8
}

// Lerp linearly interpolates between two RGB colors.
func Lerp(a, b RGB, t float64) RGB {
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return RGB{
		R: uint8(math.Round(float64(a.R) + (float64(b.R)-float64(a.R))*t)),
		G: uint8(math.Round(float64(a.G) + (float64(b.G)-float64(a.G))*t)),
		B: uint8(math.Round(float64(a.B) + (float64(b.B)-float64(a.B))*t)),
	}
}

// ParseHex parses "#rrggbb" or "rrggbb".
func ParseHex(s string) (RGB, bool) {
	s = strings.TrimSpace(strings.Trim(s, `"`))
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		return RGB{}, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return RGB{}, false
	}
	return RGB{
		R: uint8((v >> 16) & 0xff),
		G: uint8((v >> 8) & 0xff),
		B: uint8(v & 0xff),
	}, true
}

// Theme defines the muted btop-inspired color palette.
type Theme struct {
	Name      string
	Mono      bool
	Bg        RGB
	Surface   RGB
	EmptyCell RGB
	SelBg     RGB
	Border    RGB
	Div       RGB
	Text      RGB
	Subtext   RGB
	Dim       RGB
	Hi        RGB

	// Restrained single-hue waveform ramps (no rainbow noise)
	CPULo RGB
	CPUHi RGB
	GPULo RGB
	GPUHi RGB

	// Disk map: 2 calm colors + live I/O write pulse
	DiskOK   RGB
	DiskFrag RGB
	DiskLive RGB

	// Loading / progress bar gradient: pale yellow-green -> pale mint -> pale sky-blue
	BarStart RGB
	BarMid   RGB
	BarEnd   RGB

	// RAM/Process shared 1:1 pastel palette + cache tone
	ProcColors []RGB
	CacheCol   RGB
}

// DefaultTheme returns the muted Catppuccin Mocha palette.
func DefaultTheme() Theme {
	return Theme{
		Name:      "catppuccin-mocha",
		Bg:        RGB{30, 30, 46},    // #1e1e2e
		Surface:   RGB{49, 50, 68},    // #313244
		EmptyCell: RGB{42, 43, 60},    // #2a2b3c
		SelBg:     RGB{53, 53, 67},    // #353543
		Border:    RGB{88, 91, 112},   // #585b70
		Div:       RGB{69, 71, 90},    // #45475a
		Text:      RGB{205, 214, 244}, // #cdd6f4
		Subtext:   RGB{166, 173, 200}, // #a6adc8
		Dim:       RGB{127, 132, 156}, // #7f849c
		Hi:        RGB{137, 180, 250}, // #89b4fa

		CPULo: RGB{76, 128, 122},
		CPUHi: RGB{148, 226, 213}, // #94e2d5
		GPULo: RGB{110, 92, 140},
		GPUHi: RGB{203, 166, 247}, // #cba6f7

		DiskOK:   RGB{148, 204, 152}, // calm sage green
		DiskFrag: RGB{224, 142, 138}, // calm muted coral-rose
		DiskLive: RGB{137, 180, 250}, // soft blue live pulse

		BarStart: RGB{222, 232, 166}, // pale yellow-green (#dee8a6)
		BarMid:   RGB{164, 224, 204}, // pale mint-teal    (#a4e0cc)
		BarEnd:   RGB{144, 192, 250}, // pale sky-blue     (#90c0fa)

		ProcColors: []RGB{
			{137, 180, 250}, // soft blue
			{203, 166, 247}, // soft mauve
			{148, 226, 213}, // soft teal
			{166, 227, 161}, // soft sage
			{249, 226, 175}, // soft butter
			{250, 179, 135}, // soft peach
			{243, 139, 168}, // soft rose
			{180, 190, 254}, // soft lavender
			{137, 220, 235}, // soft sky
			{245, 194, 231}, // soft pink
		},
		CacheCol: RGB{108, 112, 134},
	}
}

// LoadTheme builds a Theme, optionally applying a btop .theme file or auto-detecting
// ~/.config/btop/themes/current.theme when themePath == "".
func LoadTheme(themePath string, mono bool) Theme {
	th := DefaultTheme()
	if mono {
		th.Mono = true
		th.Name = "mono"
		return th
	}
	if themePath == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			candidate := filepath.Join(home, ".config", "btop", "themes", "current.theme")
			if _, err := os.Stat(candidate); err == nil {
				themePath = candidate
			}
		}
	}
	if themePath != "" {
		if data, err := os.ReadFile(themePath); err == nil {
			ApplyBtopTheme(&th, string(data))
			th.Name = filepath.Base(themePath)
		}
	}
	return th
}

// ApplyBtopTheme parses btop `theme[key]="#rrggbb"` pairs into an existing Theme.
func ApplyBtopTheme(th *Theme, content string) {
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(line, "theme[") {
			continue
		}
		closeIdx := strings.Index(line, "]")
		eqIdx := strings.Index(line, "=")
		if closeIdx < 0 || eqIdx < closeIdx {
			continue
		}
		key := line[len("theme["):closeIdx]
		val := strings.TrimSpace(line[eqIdx+1:])
		col, ok := ParseHex(val)
		if !ok {
			continue
		}
		switch key {
		case "main_bg":
			th.Bg = col
			th.EmptyCell = Lerp(col, RGB{128, 132, 156}, 0.14)
		case "main_fg":
			th.Text = col
			th.Subtext = Lerp(col, th.Bg, 0.24)
			th.Dim = Lerp(col, th.Bg, 0.45)
		case "selected_bg":
			th.SelBg = col
		case "hi_fg":
			th.Hi = col
			th.DiskLive = col
		case "div_line":
			th.Div = col
			th.Border = Lerp(col, th.Text, 0.18)
		case "cpu_start":
			th.CPUHi = col
			th.CPULo = Lerp(th.Bg, col, 0.45)
		case "cpu_end":
			th.GPUHi = col
			th.GPULo = Lerp(th.Bg, col, 0.45)
		case "temp_start":
			th.DiskOK = Lerp(col, th.Subtext, 0.12)
		case "temp_end":
			th.DiskFrag = Lerp(col, th.Subtext, 0.12)
		}
	}
}
