# SYSWATCH — Architecture & Technical Documentation

> Strictly read-only, cross-platform (`Linux` + `Windows`, `CGO_ENABLED=0`) terminal system & real-time physical disk fragmentation monitor written in Go.

## 1. Design Principles

1. **Strictly Read-Only**: Zero destructive operations anywhere in the binary — no process termination (`kill`), no file deletion, no filesystem writes, no defragmentation execution. Every file opened for extent inspection uses `O_RDONLY | O_NOFOLLOW` (Linux) or `FILE_READ_ATTRIBUTES` (Windows).
2. **Pure Go Static Cross-Compilation**: `CGO_ENABLED=0` builds clean static binaries for both `linux/amd64` (`dist/syswatch`) and `windows/amd64` (`dist/syswatch.exe`) from a single codebase using OS build tags (`*_linux.go`, `*_windows.go`).
3. **Calm `btop`-Style Information Density**:
   - Muted Catppuccin Mocha palette by default, auto-loading `~/.config/btop/themes/current.theme` when present, plus `--theme <file>` and `--mono` plain glyph mode.
   - 1:1 color binding between the RAM visual (`map` or `donut`) and the process/group table (`proc`) eliminates redundant legends.
   - Transparent terminal background with subtle `·` dots for free space on both the RAM and Disk maps.
   - Responsive geometry scaling from compact `90×30` terminals up to `240×65+` ultrawide screens.

---

## 2. Repository & Package Layout

```text
syswatch/
├── cmd/syswatch/
│   └── main.go                  # CLI flags, --once mode, Bubble Tea program entry
├── internal/
│   ├── sysinfo/                 # OS telemetry (CPU, RAM, Swap, buddyinfo, processes, Docker cache)
│   │   ├── types.go             # Cross-platform Snapshot, MemStats, CPUStats, ProcessInfo
│   │   ├── sysinfo_linux.go     # /proc/meminfo, /proc/buddyinfo, /proc/stat (8-col), /proc/<pid>/stat
│   │   ├── sysinfo_windows.go   # GlobalMemoryStatusEx, GetSystemTimes, Toolhelp32/PSAPI
│   │   ├── docker.go            # Non-blocking async 30s-TTL `docker ps` container name cache
│   │   └── sysinfo_test.go      # Unit tests (meminfo, buddyinfo, VM guest/guest_nice, proc stat)
│   ├── grouping/                # Semantic process grouping & stable palette color pinning
│   │   ├── grouping.go          # Worktree/repo, Docker container, runtime categories, ColorPinner
│   │   └── grouping_test.go
│   ├── gpu/                     # Multi-vendor GPU telemetry (NVIDIA, AMD, Intel, Windows PDH)
│   │   ├── types.go             # Stats (HasUtil, UtilLabel, GTAwakePct), Collector + Close()
│   │   ├── nvidia.go            # `nvidia-smi` CSV parser (1.5s timeout)
│   │   ├── gpu_linux.go         # AMD sysfs + Intel card-bound i915 PMU (rcs0-busy) & RC6 (GT awake)
│   │   ├── gpu_windows.go       # NVIDIA -> Windows PDH GPU Engine / Adapter Memory counters
│   │   ├── gpu_test.go
│   │   └── gpu_linux_test.go
│   ├── disk/                    # Real physical disk fragmentation mapper + I/O throughput
│   │   ├── types.go             # Volume, Extent, FragSnapshot (4096 buckets), MergeContiguousExtents
│   │   ├── fiemap_linux.go      # ioctl(FS_IOC_FIEMAP), btrfs multi-subvol st_dev filter, /proc/diskstats
│   │   ├── extents_windows.go   # DeviceIoControl(FSCTL_GET_RETRIEVAL_POINTERS), PDH PhysicalDisk
│   │   ├── live_mapper.go       # 2-worker BFS scanner, fsnotify live incremental updates, top-24 min-heap
│   │   └── disk_test.go
│   └── ui/                      # Custom 2D cell-grid TUI renderer (Bubble Tea)
│       ├── theme.go             # Catppuccin Mocha palette, btop .theme parser, 3-stop bar gradient
│       ├── grid.go              # Zero-overflow 2D ANSI truecolor/mono Grid + rounded btop boxes
│       ├── ram_view.go          # Default 1:1 mini-square RAM map (▀/▄/█/·) + 'v' half-block donut
│       ├── silicon.go           # Live Silicon Transistor Cascade die simulator + DrawGradientBar
│       ├── dual_graph.go        # Horizontally mirrored Braille CPU↑ / GPU↓ waveform (NOW on left)
│       ├── proc_table.go        # 1:1 color-linked proc/group table with scroll & sort
│       ├── disk_map.go          # Full-panel 2-color fine disk map + F3 Top Frags + F1/F2 modals
│       ├── app.go               # Bubble Tea Model, single in-flight poll guard, cached rows
│       ├── demo.go              # Animated 16-core + RTX 4070 demo generator
│       └── ui_test.go           # Frame dimension, border, mono, overlay & read-only invariant tests
├── docs/
│   └── ARCHITECTURE.md          # This document
├── Makefile                     # build (Linux+Windows), test (-race), vet (Linux+Windows), clean
├── LICENSE                      # MIT
└── README.md                    # Public overview & usage
```

---

## 3. Telemetry Formulas & Platform Internals

### CPU & Process Accounting (`internal/sysinfo`)
- **Linux `/proc/stat`**: Single unified parser `parseCPUTickLine` sums **only the first 8 columns** (`user, nice, system, idle, iowait, irq, softirq, steal`). Columns 9–10 (`guest`, `guest_nice`) are excluded because Linux already accounts `guest` inside `user` and `guest_nice` inside `nice` (preventing double-counting under KVM/QEMU).
- **Per-core utilization**: Computed from `cpu0..cpuN` deltas and fed directly into the CPU die zones of the Silicon Cascade visualizer.
- **Low-overhead per-process scanning**:
  - Reads `/proc/<pid>/stat` **once per PID** (`ParseProcStat`) to extract `comm` (safely handling spaces and nested parentheses), `utime+stime`, `num_threads`, `starttime`, and `rss` pages — replacing separate `/status` and `/comm` reads.
  - Keys both CPU delta state and metadata cache (`cmdline`, `cgroup`, `cwd`, 15s TTL) by **`(PID, startTime)`** to eliminate false readings on PID reuse.
  - Disables metadata reads automatically (`SetNeedMeta(false)`) when toggled to individual PID mode (`F6`).
- **Async Docker naming (`DockerCache`)**: `docker ps --no-trunc` runs strictly in a background goroutine (30s TTL) and ONLY when semantic grouping is active and at least one process carries a `ContainerID`. The UI render path only performs a non-blocking read of `CachedNames()`.

### Memory & Swap (`internal/sysinfo`)
- **Linux**: `Used (InUse) = MemTotal - MemAvailable` (matching modern Linux `btop` and `free -h`), with reclaimable `FileCache = Buffers + Cached + SReclaimable - Shmem`.
- **Physical RAM fragmentation**: Computed from `/proc/buddyinfo` as the share of free pages trapped in small orders (`order < 3`, i.e., `< 32 KiB`).
- **Windows**: `GlobalMemoryStatusEx` + pagefile stats.

### Multi-Vendor GPU Telemetry (`internal/gpu`)
| Vendor / OS | Primary Source | Semantics & Fallback |
|---|---|---|
| NVIDIA (Linux & Windows) | `nvidia-smi` CSV (1.5s timeout) | Engine busy %, graphics MHz, VRAM used/total, °C, W |
| AMD (Linux) | `/sys/class/drm/card*/device/gpu_busy_percent`, VRAM & `hwmon` | True engine busy %, VRAM, °C, W |
| Intel (Linux) | Card-bound `i915` PMU `rcs0-busy` (`perf_event_open`, PCI-resolved `/sys/devices/i915_<pci>`, CPU from `cpumask`) | Reported honestly as **`GPU Render %`** when permitted (e.g., `cap_perfmon`). Without PMU access, engine util shows **`N/A`** alongside real `gt_act_freq_mhz` and independent **`GT awake %`** from `rc6_residency_ms` — never mixing distinct quantities into a heuristic. |
| Windows (non-NVIDIA) | PDH `\GPU Engine(*)\Utilization Percentage` & `\GPU Adapter Memory(*)\Dedicated Usage` | Engine busy % & dedicated VRAM |

All GPU resources (`i915` PMU fd on Linux, PDH query handle on Windows) are released cleanly via `gpu.Collector.Close()` inside `ui.Model.Close()`.

### Real-Time Physical Disk Fragmentation (`internal/disk`)
- **Linux**: Read-only `ioctl(FS_IOC_FIEMAP = 0xC020660B)` across regular files without `sudo`.
  - **btrfs subvolumes**: `sameFilesystemFilter` inspects `/proc/mounts` to allow all `st_dev` IDs backed by the same physical block device (e.g. `/@`, `/@home`, `/@pkg`, `/@log` on `/dev/mapper/root`) while excluding virtual filesystems and other drives.
  - **btrfs compressed extents**: `MergeContiguousExtents` accounts for `FIEMAP_EXTENT_ENCODED` (`0x0008`), merging back-to-back compressed chunks within allocation stride so healthy `zstd` files are not falsely flagged as fragmented.
  - **Throughput**: Whole-disk sector deltas from `/proc/diskstats`.
- **Windows**: Read-only `DeviceIoControl(FSCTL_GET_RETRIEVAL_POINTERS)` + cluster size via `GetDiskFreeSpaceW` + PDH `PhysicalDisk(_Total)` throughput.
- **Background Live Mapper (`LiveMapper`)**:
  - 2 polite BFS workers (`bfsMinFileSize = 64 KiB`, cap 80,000 files) map `4096` internal physical buckets cleanly without pegging low-core laptops.
  - `fsnotify` incrementally rescans created/modified files and removes deleted ones, flashing touched blocks in soft blue (`Live I/O`) for 2.5s.
  - `UpdateVolumeStats` updates `UsedBytes`/`FreeBytes` directly without invalidating the physical extent cache unless `TotalBytes` changes.
  - Top 24 most-fragmented files (`F3`) are maintained via a bounded min-heap (`O(F log 24)`).

---

## 4. Concurrency & Render Architecture (`internal/ui`)

- **Single In-Flight Poll Guard**: `Model.collecting` prevents overlapping telemetry goroutines when a slow probe (e.g. `nvidia-smi` taking >1s) exceeds the refresh interval; stale snapshots can never overwrite fresher ones.
- **Zero Blocking Sleep in Interactive Mode**: First `Collect()` establishes baseline counters in `< 2ms`; the next tick computes exact deltas. `--once` performs a brief wait on the CLI side before calling `Model.Refresh()`.
- **Cached Process/Group Rows**: `grouping.BuildGroups` + `ColorPinner` only run when fresh telemetry arrives (1/sec) or when the user changes sort (`F5`) / mode (`F6`), keeping the ~6 FPS (`160ms`) Silicon Cascade animation lightweight.
- **2D Canvas (`Grid`)**: All panels draw into a fixed `W×H` cell buffer serialized to truecolor ANSI (or monochrome shade glyphs), guaranteeing exact frame dimensions and zero border corruption on resize.

---

## 5. Build, Verification & Optional Capabilities

```bash
# Run race-enabled unit & integration tests across all packages
make test

# Static analysis for both Linux and Windows targets
make vet

# Cross-compile static CGO_ENABLED=0 binaries into dist/
make build

# Optional (Linux Intel iGPU): grant cap_perfmon for exact i915 Render busy% parity with btop
sudo setcap cap_perfmon+ep ./dist/syswatch
```
