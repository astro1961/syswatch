package grouping

import (
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/astro1961/syswatch/internal/sysinfo"
)

const (
	OtherLabel = "Other"
	FoldBelow  = 64 * 1024 * 1024 // 64 MiB threshold for folding tiny groups
	MaxGroups  = 12
)

var (
	worktreeRe    = regexp.MustCompile(`/([^/\s]+?)(?:_\d+)?__worktrees/([^/\s]+)`)
	repoRe        = regexp.MustCompile(`/(?:github-repos|projects|repos|src)/([^/\s]+)`)
	checkoutRe    = regexp.MustCompile(`/(?:home|Users)/[^/\s]+/([^/\s]+?)_\d+(?:[/\s]|$)`)
	containerWtRe = regexp.MustCompile(`^(.+?)-wt-(.+)$`)
	scriptHostRe  = regexp.MustCompile(`^(?:node|bun|deno|python[\d.]*|ruby|perl)$`)
)

// Group aggregates related OS processes under a meaningful label (project, container, category, or binary).
type Group struct {
	Key        string
	IsProject  bool
	MemBytes   uint64
	CPUPct     float64
	Count      int
	LeadPID    int
	ColorIndex int // Assigned by ColorPinner (-1 if uncolored / "Other")
}

// SortMode determines process/group list ordering.
type SortMode int

const (
	SortByMem SortMode = iota
	SortByCPU
	SortByPID
)

func (s SortMode) Label() string {
	switch s {
	case SortByCPU:
		return "↓ CPU"
	case SortByPID:
		return "↑ PID"
	default:
		return "↓ MEM"
	}
}

// ColorPinner preserves palette color indices across frames so slices and process rows never flicker.
type ColorPinner struct {
	paletteSize int
	active      map[string]int
	last        map[string]int
}

// NewColorPinner creates a stable color pinner for `paletteSize` distinct palette slots.
func NewColorPinner(paletteSize int) *ColorPinner {
	return &ColorPinner{
		paletteSize: paletteSize,
		active:      make(map[string]int),
		last:        make(map[string]int),
	}
}

// Pin assigns stable ColorIndex (0..paletteSize-1) to the top groups, and -1 to the rest.
func (p *ColorPinner) Pin(groups []Group) {
	limit := min(p.paletteSize, len(groups))
	shownKeys := make(map[string]bool, limit)
	for i := 0; i < limit; i++ {
		if groups[i].Key != OtherLabel {
			shownKeys[groups[i].Key] = true
		}
	}
	for k := range p.active {
		if !shownKeys[k] {
			delete(p.active, k)
		}
	}
	taken := make(map[int]bool, len(p.active))
	for _, idx := range p.active {
		taken[idx] = true
	}

	for i := range groups {
		if i >= limit || groups[i].Key == OtherLabel {
			groups[i].ColorIndex = -1
			continue
		}
		key := groups[i].Key
		if idx, ok := p.active[key]; ok {
			groups[i].ColorIndex = idx
			continue
		}
		chosen := -1
		if prev, ok := p.last[key]; ok && !taken[prev] {
			chosen = prev
		} else {
			for slot := 0; slot < p.paletteSize; slot++ {
				if !taken[slot] {
					chosen = slot
					break
				}
			}
		}
		if chosen >= 0 {
			p.active[key] = chosen
			p.last[key] = chosen
			taken[chosen] = true
		}
		groups[i].ColorIndex = chosen
	}
}

// BuildGroups groups processes semantically (project/worktree -> Docker container -> category -> script/binary).
func BuildGroups(procs []sysinfo.ProcessInfo, dockerNames map[string]string, sortMode SortMode) []Group {
	byKey := make(map[string]*Group, 64)

	for _, pr := range procs {
		proj, isProj := detectProjectOrContainer(pr, dockerNames)
		key := proj
		if key == "" {
			key = miscCategory(pr)
		}
		if key == OtherLabel {
			if cwdProj := projectInPath(normalizePath(pr.CWD)); cwdProj != "" {
				key = cwdProj
				isProj = true
			} else {
				key = programName(pr)
			}
		}
		g, ok := byKey[key]
		if !ok {
			g = &Group{
				Key:        key,
				IsProject:  isProj,
				LeadPID:    pr.PID,
				ColorIndex: -1,
			}
			byKey[key] = g
		}
		if pr.MemBytes > 0 && (g.Count == 0 || pr.PID < g.LeadPID) {
			g.LeadPID = pr.PID
		}
		g.MemBytes += pr.MemBytes
		g.CPUPct += pr.CPUPct
		g.Count++
	}

	ranked := make([]Group, 0, len(byKey))
	var other Group
	other.Key = OtherLabel
	other.ColorIndex = -1

	for _, g := range byKey {
		if g.Key == OtherLabel {
			other.MemBytes += g.MemBytes
			other.CPUPct += g.CPUPct
			other.Count += g.Count
			continue
		}
		ranked = append(ranked, *g)
	}

	sortGroups(ranked, sortMode)

	keep := make([]Group, 0, MaxGroups+1)
	for _, g := range ranked {
		if len(keep) < MaxGroups && (g.MemBytes >= FoldBelow || sortMode == SortByCPU && g.CPUPct >= 5.0) {
			keep = append(keep, g)
		} else {
			other.MemBytes += g.MemBytes
			other.CPUPct += g.CPUPct
			other.Count += g.Count
		}
	}
	if other.MemBytes > 0 || other.Count > 0 {
		keep = append(keep, other)
	}
	return keep
}

// BuildIndividual converts raw processes into single-process Group rows (PID mode).
func BuildIndividual(procs []sysinfo.ProcessInfo, sortMode SortMode) []Group {
	out := make([]Group, 0, len(procs))
	for _, pr := range procs {
		name := cleanBinaryName(pr.Name)
		if name == "" {
			name = "proc"
		}
		out = append(out, Group{
			Key:        name,
			MemBytes:   pr.MemBytes,
			CPUPct:     pr.CPUPct,
			Count:      1,
			LeadPID:    pr.PID,
			ColorIndex: -1,
		})
	}
	sortGroups(out, sortMode)
	return out
}

func sortGroups(groups []Group, mode SortMode) {
	sort.Slice(groups, func(i, j int) bool {
		switch mode {
		case SortByCPU:
			if groups[i].CPUPct != groups[j].CPUPct {
				return groups[i].CPUPct > groups[j].CPUPct
			}
			return groups[i].MemBytes > groups[j].MemBytes
		case SortByPID:
			return groups[i].LeadPID < groups[j].LeadPID
		default:
			if groups[i].MemBytes != groups[j].MemBytes {
				return groups[i].MemBytes > groups[j].MemBytes
			}
			return groups[i].CPUPct > groups[j].CPUPct
		}
	})
}

func normalizePath(s string) string {
	return strings.ReplaceAll(s, "\\", "/")
}

func cleanBinaryName(s string) string {
	s = strings.TrimSpace(s)
	lower := strings.ToLower(s)
	if strings.HasSuffix(lower, ".exe") {
		s = s[:len(s)-4]
	}
	return s
}

func projectInPath(text string) string {
	if m := worktreeRe.FindStringSubmatch(text); m != nil {
		return m[1] + "/" + m[2]
	}
	if m := repoRe.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	if m := checkoutRe.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

func detectProjectOrContainer(pr sysinfo.ProcessInfo, dockerNames map[string]string) (string, bool) {
	if pr.ContainerID != "" {
		cname := dockerNames[pr.ContainerID]
		if cname == "" && len(pr.ContainerID) >= 12 {
			cname = pr.ContainerID[:12]
		}
		if m := containerWtRe.FindStringSubmatch(cname); m != nil {
			return m[1] + "/" + m[2], true
		}
		if cname != "" {
			return "docker:" + cname, true
		}
	}
	if p := projectInPath(normalizePath(pr.Args)); p != "" {
		return p, true
	}
	return "", false
}

func miscCategory(pr sysinfo.ProcessInfo) string {
	c := strings.ToLower(cleanBinaryName(pr.Name))
	a := strings.ToLower(normalizePath(pr.Args))
	first := c
	if fields := strings.Fields(a); len(fields) > 0 {
		first = fields[0]
	}
	switch {
	case c == "claude" || strings.HasPrefix(c, "claude-") || strings.HasSuffix(first, "/claude"):
		return "claude"
	case c == "opencode" || c == "codex" || c == "antigravity" || c == "cursor-agent":
		return c
	case strings.Contains(c, "chrome") || strings.Contains(c, "chromium") || strings.Contains(c, "msedge") || strings.Contains(c, "firefox"):
		if strings.Contains(a, "puppeteer") || strings.Contains(a, "playwright") {
			return "browser-auto"
		}
		return "browser"
	case strings.Contains(a, "mcp-server") || strings.Contains(c, "mcp"):
		return "mcp-servers"
	case c == "dockerd" || c == "containerd" || c == "docker-proxy" || c == "runc" || strings.HasPrefix(c, "containerd-shim"):
		return "docker-engine"
	case c == "vmmem" || c == "vmmemwsl":
		return "wsl-vm"
	case c == "git" || c == "pnpm" || c == "npm" || c == "npx" || c == "esbuild" || c == "gopls" || strings.Contains(a, "language-server"):
		return "dev-tools"
	case c == "bash" || c == "sh" || c == "zsh" || c == "fish" || c == "pwsh" || c == "powershell" || c == "cmd" || c == "nvim" || c == "vim" || strings.HasPrefix(c, "tmux"):
		return "shells"
	default:
		return OtherLabel
	}
}

func programName(pr sysinfo.ProcessInfo) string {
	args := normalizePath(pr.Args)
	fields := strings.Fields(args)
	if len(fields) > 1 {
		base := strings.ToLower(cleanBinaryName(filepath.Base(fields[0])))
		if scriptHostRe.MatchString(base) {
			for _, w := range fields[1:] {
				if strings.HasPrefix(w, "-") {
					continue
				}
				sb := filepath.Base(w)
				ext := filepath.Ext(sb)
				if ext != "" && len(sb) > len(ext) {
					sb = sb[:len(sb)-len(ext)]
				}
				if sb != "" && sb != "." {
					return sb
				}
				break
			}
		}
	}
	name := cleanBinaryName(pr.Name)
	if name == "" {
		return OtherLabel
	}
	return name
}
