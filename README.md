# SYSWATCH

A clean, **strictly read-only** cross-platform (`Linux` + `Windows`) terminal dashboard in the style of `btop`, featuring real-time physical disk fragmentation mapping, a 1:1 color-linked RAM map/donut, and mirrored Braille `CPU ↑ / GPU ↓` waveforms.

Built in pure Go (`CGO_ENABLED=0`) with zero destructive actions: `syswatch` never kills processes, never deletes files, and never modifies disks.

## Features

- **Panoramic `mem · cpu ↑ / gpu ↓` panel**:
  - **RAM 1:1 mini-square map (`▀` half-blocks) by default**, with instant toggle to a **colored half-block RAM donut** via `v`.
  - Linux `/proc/buddyinfo` physical RAM fragmentation score.
  - **Silicon Transistor Cascade Die (`silicon`, default)** driven by real per-core CPU utilization (`/proc/stat`) + `L3` cache-line strip & GPU SIMD shader waves, with instant toggle to the **horizontally mirrored Braille waveform (`wave`)** via `w`.
  - Smooth pale yellow-green → pale sky-blue gradient progress bars (`CPU`, `GPU`, `Swap`, `VRAM`, `Disk Used`).
  - Multi-vendor GPU telemetry: NVIDIA (`nvidia-smi`), AMD (`amdgpu` sysfs), Intel (`i915` card-bound PMU `rcs0-busy` reported honestly as `GPU Render %` when `cap_perfmon` is granted, or `N/A` + active MHz + separate `GT awake %` via `rc6_residency_ms`), and Windows PDH / `nvidia-smi`.
- **1:1 Color-Matched Process & Semantic Group Table (`proc`)**:
  - Each process or semantic group (project/worktree, Docker container, runtime category) shares the exact color of its RAM block/slice — no redundant legend.
  - Stable color pinning across refreshes; switch between **Semantic Groups** and **Individual PIDs** with `F6`.
- **Real-Time Physical Disk Fragmentation Map (`disk map`)**:
  - High-density 1:1 mini-square matrix (`▀` half-blocks, 1,000+ blocks) using only **2 calm colors** (sage green = contiguous, muted coral = fragmented hotspots; luminance = occupancy) + soft blue live I/O write pulses.
  - **Linux**: real physical extents via read-only `ioctl(FS_IOC_FIEMAP)` (works without `sudo` on `ext4`, `xfs`, `btrfs`, `f2fs`) + live incremental updates via `fsnotify` and throughput via `/proc/diskstats`.
  - **Windows**: real NTFS/ReFS physical extents via `DeviceIoControl(FSCTL_GET_RETRIEVAL_POINTERS)` + live `fsnotify` updates and PDH disk throughput.
- **Calm `btop` Palette**:
  - Soft Catppuccin Mocha palette by default.
  - Auto-loads `~/.config/btop/themes/current.theme` when present, plus `--theme <file>` and `--mono` plain ASCII/shade mode.

## Keybindings (Read-Only)

| Key | Action |
|---|---|
| `v` | Toggle RAM view: mini-square map ↔ half-block donut |
| `w` | Toggle CPU/GPU panel: silicon transistor cascade ↔ Braille waveform |
| `F2` / `d` | Select monitored disk volume |
| `F3` / `m` | Toggle Disk Map ↔ Top Fragmented Files table |
| `F5` / `s` | Cycle sort order (`↓ MEM` → `↓ CPU` → `↑ PID`) |
| `F6` / `g` | Toggle Semantic Groups ↔ Individual PIDs |
| `+` / `-` | Zoom disk fragmentation map (`1x` / `2x` / `4x` / `8x`) |
| `↑` / `↓` / `j` / `k` | Scroll process list or volume selector |
| `F1` / `?` | Help overlay |
| `F10` / `q` / `Ctrl+C` | Quit |

## Build & Run

Requires Go 1.22+.

```bash
# Build both Linux and Windows static binaries (CGO_ENABLED=0)
make build

# Run live dashboard
./dist/syswatch

# Run live single-frame snapshot (great for quick checks)
./dist/syswatch --once

# Run animated demo mode (or start directly in donut RAM view)
./dist/syswatch --demo
./dist/syswatch --ram-view donut
```

### CLI Flags

| Flag | Default | Description |
|---|---|---|
| `--interval` | `1s` | Telemetry refresh interval |
| `--disk` | auto (`/`, `C:\`) | Volume device or mount point to monitor |
| `--scan-root` | user home on volume | Directory root scanned for physical extents |
| `--ram-view` | `map` | Initial RAM visual: `map` or `donut` |
| `--graph` | `silicon` | Initial CPU/GPU visual: `silicon` (transistor cascade) or `wave` (Braille histogram) |
| `--theme` | auto (`btop` theme) | Path to a `btop` `.theme` file |
| `--mono` | `false` | Disable ANSI colors (monochrome shade glyphs) |
| `--demo` | `false` | Animated synthetic telemetry |
| `--once` | `false` | Render one frame to stdout and exit |
| `--width`, `--height` | `114`, `34` | Frame dimensions for `--once` mode |
| `--version` | `false` | Print version and exit |

## Testing & Verification

```bash
make test   # go test -v -race ./...
make vet    # go vet ./... + GOOS=windows GOARCH=amd64 go vet ./...
```

## License

MIT — see [LICENSE](LICENSE).
