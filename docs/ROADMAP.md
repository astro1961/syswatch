# SYSWATCH — Roadmap & Update Plan

## v0.1.x — Public GitHub Release Prep

- [ ] Remove untracked temporary image (`e57c0aada1b52994aedd1424eb0193a2.jpg`) from repository root.
- [ ] Polish public [README.md](../README.md) for GitHub (live terminal screenshots/GIFs, badges, installation & build instructions, optional `setcap cap_perfmon+ep` note for Intel i915 Render busy%).
- [ ] Publish repository on GitHub under MIT license and tag `v0.1.0`.

---

## v0.2 — Hardware Coverage & Multi-GPU

- [ ] **AMD GPU on Linux (`amdgpu`)**:
  - Parse active core clock (`FreqMHz`) from `pp_dpm_sclk` (`*`-marked active state).
  - Resolve real adapter model name (PCI subsystem / `product_name` / `pci.ids` fallback) instead of generic `"AMD GPU"`.
- [ ] **Intel Arc / Lunar Lake (`xe` kernel driver)**:
  - Add `xe` sysfs and PMU event support alongside classic `i915`.
- [ ] **NVIDIA Low-Overhead Telemetry**:
  - Optional direct NVML binding (`libnvidia-ml.so` / `nvml.dll` via pure-Go dynamic loading) as a faster replacement for spawning `nvidia-smi` every second.
- [ ] **Windows AMD/Intel Extended Sensors**:
  - Optional ADLX / IGCL support for clocks, temperatures, and wattage where Windows PDH only exposes utilization and VRAM.
- [ ] **Multi-GPU Switcher**:
  - Detect all GPUs on hybrid systems (e.g. Intel iGPU + discrete NVIDIA/AMD) and allow switching the active GPU in the TUI.

---

## v0.2 — Observability, Crash Reporting & Self-Diagnostics

- [ ] **Local Structured Logging (`log/slog`, zero external deps)**:
  - Opt-in `--log-file <path>` and `--log-level debug|info|warn|error` writing compact JSONL.
  - Record startup environment (OS, arch, Go version, terminal size, detected GPU vendor, volume FS type, PMU/FIEMAP availability), slow collector warnings, skipped overlapping ticks, and watcher errors.
- [ ] **Panic Recovery & Automatic Sanitized Crash Dumps**:
  - Global panic guard around Bubble Tea loop and background workers so the terminal always exits alt-screen/raw mode cleanly.
  - Write sanitized crash report (stack trace + runtime context, strictly stripping filenames, process cmdlines, hostnames, and usernames) to `~/.local/state/syswatch/crashes/` (Linux) or `%LOCALAPPDATA%\syswatch\crashes\` (Windows).
- [ ] **Internal Self-Metrics**:
  - Track `syswatch`'s own collector latency (ms), frame render latency (ms), skipped poll ticks, disk scan throughput, and non-fatal error counters.
- [ ] **Opt-In Remote Crash & Metrics Shipping (Strictly OFF by Default)**:
  - Explicit opt-in via `--telemetry-url` / `SYSWATCH_TELEMETRY_URL` (disabled unless explicitly configured by the user).
  - Non-blocking asynchronous HTTPS POST of strictly sanitized crash dumps and aggregated runtime self-metrics to a user-controlled HTTP/Webhook endpoint for active testing and bug triage.
