package grouping

import (
	"testing"

	"github.com/astro1961/syswatch/internal/sysinfo"
)

func TestBuildGroupsCrossPlatform(t *testing.T) {
	const MiB = 1024 * 1024
	procs := []sysinfo.ProcessInfo{
		{PID: 10, Name: "node.exe", Args: `C:\Users\dev\projects\shop-api\server.js`, MemBytes: 400 * MiB, CPUPct: 5},
		{PID: 11, Name: "python3", Args: "/home/dev/acme__worktrees/feat-auth/app.py", MemBytes: 300 * MiB, CPUPct: 12},
		{PID: 12, Name: "chrome.exe", Args: `C:\Program Files\Google\Chrome\chrome.exe`, MemBytes: 900 * MiB, CPUPct: 8},
		{PID: 13, Name: "postgres", Args: "postgres -D /var/lib", ContainerID: "abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890", MemBytes: 500 * MiB},
		{PID: 14, Name: "tiny", Args: "tiny", MemBytes: 10 * MiB},
	}
	docker := map[string]string{
		"abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890": "hindsight-pg",
	}

	groups := BuildGroups(procs, docker, SortByMem)
	if len(groups) != 5 { // browser, docker:hindsight-pg, shop-api, acme/feat-auth, Other
		t.Fatalf("expected 5 groups, got %d: %+v", len(groups), groups)
	}
	if groups[0].Key != "browser" {
		t.Fatalf("expected top group browser, got %s", groups[0].Key)
	}
	if groups[1].Key != "docker:hindsight-pg" {
		t.Fatalf("expected second group docker:hindsight-pg, got %s", groups[1].Key)
	}
	if groups[2].Key != "shop-api" {
		t.Fatalf("expected third group shop-api, got %s", groups[2].Key)
	}
	if groups[3].Key != "acme/feat-auth" {
		t.Fatalf("expected fourth group acme/feat-auth, got %s", groups[3].Key)
	}
	if groups[4].Key != OtherLabel || groups[4].MemBytes != 10*MiB {
		t.Fatalf("expected Other group with 10 MiB, got %+v", groups[4])
	}
}

func TestColorPinnerStability(t *testing.T) {
	pinner := NewColorPinner(4)
	frame1 := []Group{
		{Key: "chrome", MemBytes: 500},
		{Key: "ollama", MemBytes: 300},
		{Key: "docker", MemBytes: 200},
	}
	pinner.Pin(frame1)
	chromeColor := frame1[0].ColorIndex
	ollamaColor := frame1[1].ColorIndex

	// Order flips on frame 2 — colors MUST stay pinned!
	frame2 := []Group{
		{Key: "ollama", MemBytes: 700},
		{Key: "chrome", MemBytes: 500},
		{Key: "docker", MemBytes: 200},
	}
	pinner.Pin(frame2)
	if frame2[0].ColorIndex != ollamaColor || frame2[1].ColorIndex != chromeColor {
		t.Fatalf("colors drifted on reorder: frame1=(%d,%d) frame2=(%d,%d)",
			chromeColor, ollamaColor, frame2[1].ColorIndex, frame2[0].ColorIndex)
	}
}
