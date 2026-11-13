# Unit F: GPU acceleration on Windows

Row: `baseline--page-capabilities#21` (WebGL and GPU acceleration). Windows BROKEN. macOS and Linux were not touched.

## State

**Not fixed on Windows.** I could not establish the cause from the code, the history and the old crash logs, so the two switches (`disable-gpu`, `disable-gpu-compositing`) are still on. Removing them would bring back a crash loop that the old logs show happening. I narrowed the cause, ruled out one candidate, found two checked ways the executable falls short of what CEF documents, and added logging that captures the crash site on one diagnostic run. Nothing was launched. Everything compiles. Only the crash-line C code was exercised, in a standalone probe (results below).

## Cause: what is established

**The crash, as observed.** These are CEF 154 spike runs on this PC on 2026-10-20. In each, a Go/MinGW host is started again as its own CEF subprocesses, the same structure as gormlin.exe, with no GPU switches. The logs are under `C:\Users\jeffr\Documents\Codex\2026-10-20\task\cef-rc02-spike-20261020\windows154-a401-*\` (`out\cef.log`, `run*.log`). Every run that got as far as painting a page shows the same thing:

- `GPU process exited unexpectedly: exit_code=-2147483645`. That code is 0x80000003, STATUS_BREAKPOINT: Chromium's deliberate crash on a failed check. The error happens three times within about 0.6 s. Each GPU process lives about 200 ms, and each exit lands in the same millisecond as the renderer's `Failed to send GpuControl.CreateCommandBuffer`, which is the first GPU context request.
- After the third exit, Chromium starts a GPU process without GL, which logs `ContextResult::kFatalFailure: Failed to create shared context for virtualization`. Pages and input keep working, but there is no GPU and no WebGL.
- No FATAL message comes before the crash, so it is a check with no message attached. The logs do not say which check.

**History of the switches.** The 2026-09-16 spike on CEF 126 recorded the same thing: "GPU process crashed and fell back twice at startup" (spike `REPORT.md` finding 5, commit `b37a3dae`). Commit `914fad2d` (2026-09-17) added `disable-gpu` with the note "GPU process crash-looped in this environment ... force software rendering". It recorded no exit code.

**Ruled out: the stack-sampling profiler.** That is the browser-process crash fixed on 2026-10-22 by `disable-stack-profiler`, which is now on every process.
- Its crash is 0xC0000005 in `ntdll!RtlVirtualUnwind2` (`gdb-crash.log` in `windows154-a401-retry2`). The GPU crash is 0x80000003.
- The fourth, GL-less GPU process comes from the same executable with the same profiler settings, and it lived for the whole run.

**The PrintWindow reason in the old comment no longer applies.** Browser screenshots now use Windows Graphics Capture of the composed window: `internal/browser/capture/native_windows.go:19-23` (`wgc_capture`), and `contracts/catalog/browser-capture.v1.md` says "no desktop DC, PrintWindow".

**Checked differences between gormlin.exe and what CEF requires of an executable that hosts its processes.** Each one affects the GPU process. None is proven to be the cause.

1. **No Windows 10 entry in the manifest. This is the leading candidate.**
   - gormlin.exe (`dist\v010`, built 2026-11-13) carries only the MinGW default manifest. WinLibs `x86_64-w64-mingw32\lib\default-manifest.o` contains `longPathAware` and `asInvoker`, and no `<compatibility>` section. I checked this by reading the PE resources.
   - Chromium reads the Windows version with `GetVersionEx` (`base/win/windows_version.cc`). Windows answers that call with 6.2 for an executable not manifested for 8.1 or 10 (Microsoft's `GetVersionExW` documentation).
   - I observed this: a probe built with the same toolchain logged `windows_version_seen_by_engine=6.2.9200 windows_version=10.0.26200`.
   - So every Gormlin CEF process (browser, GPU, renderer) tells Chromium it is running on Windows 8. CEF's own build merges a `compatibility.manifest` into every executable (`cmake/cef_macros.cmake`, `ADD_WINDOWS_MANIFEST`).
   - Experiment: I linked the probe with a `.syso` made by windres from `1 24 "compat.manifest"`. The link succeeds; ld prints `.rsrc merge failure: multiple non-default manifests` and keeps that manifest. The probe then logged `windows_version_seen_by_engine=10.0.26200`. Files are in `C:\Users\jeffr\AppData\Local\Temp\claude\5f66194b1923410b\16cb5af8-7bb4-4ee2-a3e5-ced799a8d304\scratchpad\F-gpu\harness\`.
2. **Thread stack size.** The PE stack reserve is 2 MiB (0x200000). CEF sets 8 MiB for 64-bit executables (`cmake/cef_variables.cmake`, "Increase the initial stack size to 8MiB": `/STACK:0x800000`). A stack overflow would end with 0xC00000FD, not the observed code, so this does not fit. The new recorder captures that code too.

## Change

New files:
- `internal/browser/cef/shim_child_crash_windows.c`. Runs in each CEF child process, set up in `shim_bootstrap` before `cef_execute_process`. It registers a vectored exception handler that only observes: it always returns `EXCEPTION_CONTINUE_SEARCH`. It records the first 0x80000003 (Chromium's deliberate crash), 0xC00000FD or 0xE0000008 (Chromium's out-of-memory code) as one line in the child's own `--log-file` (cef.log), or in stderr if the child was given no log file. The line has `process_type`, `exception`, `kind`, `module` (file name only), `offset`, `module_timestamp`, `module_size` (the keys for the symbol files) and `thread`. Each child also writes one start line: `recorder=installed|not_installed`, `log_file=open|not_given|open_failed`, `windows_version_seen_by_engine`, `windows_version`.
- `internal/browser/cef/shim_child_launch_windows.c`. In the browser process it adds `on_before_child_process_launch`. It reports each child's `type` and its `use-gl` and `use-angle` values, and whether `disable-gpu` and `disable-gpu-compositing` are present. It releases the command line reference that CEF hands to the callback.
- `internal/browser/cef/shim_os_version_windows.c`. Returns the version from `GetVersionEx` (what the engine is told) and from `RtlGetVersion` (the real version).
- `internal/browser/cef/shim_child_process_windows.h`. Declarations, with no CEF headers.
- `internal/browser/cef/child_process_windows.go`. Holds the `goCefChildLaunch` export and these log lines:
  - `cef.gpu_process.launch` (Info, receipt) for the first GPU process.
  - `cef.gpu_process.relaunch` (WARN, receipt) when `launch` is 2 or more, with a `cause` and an `effect`.
  - `cef.child_process.launch` (Debug, module `browser`) for other child types.
  - `cef.host.windows_version` (receipt). It is a WARN with `effect` when the engine is told an older version.

Edited files:
- `internal/browser/cef/shim_core.c`. Includes the new header, calls the recorder setup in `shim_bootstrap`, and calls `shim_child_launch_install(shim_browser_process_handler())` in `shim_start`.
- `internal/browser/cef/host.go`. One line, `logEngineWindowsVersion(h.log)`, after the `cef.host.start` receipt.
- `internal/browser/cef/shim_process_switches.c`. The comment now states the real reason for the switches and what records it. The PrintWindow claim is removed.
- `docs/manual/troubleshooting.md`. New section, "3D sites, WebGL and video are slow or do not work on Windows". It covers what users get now, why, and the log lines.

Checks run:
- The gocheck build of `./internal/browser/cef/...` exits 0.
- `gofmt -l` on both Go files is clean.
- All code files are at or below 300 lines (largest: `host.go` 288, `shim_core.c` 281).
- Standalone probe: the same C files with gcc `-Wall -Wextra` give no warnings. Run with `--type=gpu-process --log-file=...` it wrote the start line and then exactly one ERROR line for two `int3`s. `offset=0x45ed` matched the `int3` in `objdump`. A later handler still received the exception, so it only observes.
  - With no `--type`, nothing is written.
  - With a log folder that does not exist, it reported `log_file=open_failed open_error=3` and the lines went to stderr.

## The observation that establishes the cause

This needs one run of a diagnostic build. The diagnostic build is not for Jeff's profile.

1. Build this tree on Windows with the two lines `"disable-gpu"` and `"disable-gpu-compositing"` removed from `k_process_switches` in `shim_process_switches.c`.
2. Start it with a fresh `--data-root`. Check for due schedules first if the data root is a copy of a profile.
3. Open https://get.webgl.org in a tab.
4. Read the evidence:
   - Host log: `cef.gpu_process.launch`, any `cef.gpu_process.relaunch` (`launch` 2, 3, 4, with the `use_gl` value of the GPU process Chromium falls back to), and `cef.host.windows_version`.
   - `cef.log`: `GPU process exited unexpectedly: exit_code=...` and the line `[...:ERROR:gormlin_child_crash] process_type=gpu-process exception=0x80000003 kind=breakpoint module=<dll> offset=0x... module_timestamp=0x... module_size=0x... thread=main|other`.
5. **If there is no relaunch and the cube spins:** the crash is gone on CEF 156. Remove the switches, then check WebGL, a video and an agent screenshot.
6. **If it recurs:** look up `offset` in that module's symbols from CEF's Release symbols archive for `cef_binary_156.0.26+g8ea0c73+chromium-156.0.8078.88_windows64`. `module_timestamp` and `module_size` identify the exact file. That names the failing check.
7. To test candidate 1, make a second build that is the same plus a compatibility manifest in `cmd/gormlin/gormlin_windows.syso` (made from `tools/icons/gormlin.rc` plus a `1 24` manifest entry). If the crash goes away and `cef.host.windows_version` stops warning, the manifest is the fix, and the switches go in the same change.

## See it work (current build, switches kept)

The behaviour is unchanged for users. The new evidence can be checked in a normal Windows build:

1. Start Gormlin and open any page in the Browser.
2. In `logs\gormlin.log.jsonl`:
   - `cef.gpu_process.launch` with `receipt=true launch=1` and the GPU mode switches.
   - `cef.host.windows_version`. With today's manifest it is expected to be a WARN showing `windows_version_seen_by_engine=6.2.9200` and the real `windows_version`.
   - No `cef.gpu_process.relaunch`.
3. In `logs\cef.log`: one `INFO:gormlin_child_crash ... recorder=installed log_file=open` line per helper process (GPU, renderer, utility), and no `ERROR:gormlin_child_crash` line.

Log names: `cef.gpu_process.launch`, `cef.gpu_process.relaunch`, `cef.child_process.launch` (`--debug=browser`), `cef.host.windows_version`, `gormlin_child_crash` (in cef.log).

## Not compiled here

None. Every changed and new file is Windows-only. No macOS or Linux file was changed.

## Still open

- **The row itself.** WebGL and GPU acceleration on Windows are still off. They wait on the diagnostic run above.
- **Manifest (candidate 1).** It is not applied. That would change the Windows version the whole engine works from (browser process included), and the change would go unseen here. It needs the second diagnostic build. Applying it means regenerating the checked-in `gormlin_windows.syso`. The ld merge message should be looked at, and the icon checked to still be present.
- **Stack size.** 2 MiB versus CEF's 8 MiB (`-extldflags=-Wl,--stack,0x800000` in `tools/build.ps1` would match CEF). It does not match the observed exit code, so I did not change it.
- **Not seen in a Gormlin build:**
  - That CEF 156 passes `--log-file` to children. It is inferred from the CEF 154 logs, where GPU and renderer PIDs write into cef.log. If it is missing, the recorder lines go to stderr.
  - The exact switches on the GPU child's command line.
  - The new manual sentence that WebGL gets no context with the switches on. It comes from Chromium's behaviour and the fallback logs.
- **Not committed.**
