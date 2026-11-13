# State at 2026-11-13 14:35 PST

This branch holds working notes only. Delete it before the repository is made public.

## Code

- Branch `browser-input-fixes`, commit `c453ed45`: the fix wave as it stood. Compiled on Windows unit by unit.
  Not compiled as a whole on any system, not compiled at all on Linux or macOS (one unit compiled its Linux
  files in WSL), and **nothing in it has been run in the app**.
- Before it: `f95d8d00` (comments cite nothing outside the repository), `62f88758` (no person, machine path or
  private note in tracked files), `a305cebd` (128 audit corrections). Tag `v0.10.0` is on `cefa91b0`.
- Branch `mac-inwindow-spike` (`46a08f78`): one Chrome-style page inside the application window on macOS, behind
  the environment variable `GORMLIN_SPIKE_INWINDOW_URL`. Seen once showing a page inside the window. Typing into
  it, resizing, extensions and tab switching were never tried; tab switching is not built.

## Build results on `b0308e83` (14:37 to 14:51 PST)

- Windows, whole tree: build passes, gofmt clean, `go test` 132 packages pass and 0 fail, frontend type-check
  passes, frontend tests 194 pass and 4 fail (before the fix wave: 191 pass, 5 fail).
  Logs: `C:\Users\jeffr\projects\gormlin\.local-history\2026-11-13\gobuild-wave1.log`, `gotest-wave1.log`, `tsc-wave1.log`.
- Linux, whole tree in WSL: `tools/build-linux.sh` exits 0 in about 14 minutes; package at
  `/home/jeff/.cache/gormlin-linux-build-20261113T223715Z-WzuTXU/package/Gormlin`, reporting `0.10.13+b0308e83.dirty`.
  Log in WSL: `~/gormlin-witness/build-wave1.log`. Where the 14 minutes go has not been measured.
- macOS: not built.
- These are compile and test results. Nothing has been run in the app on any system.
- Known defect in this commit: on Windows, PowerShell capturing the program's output into a variable or
  redirecting it to a file receives nothing (a pipe works). Fix before a Windows build from it is used.

## Fix units

Reports are in `fix-reports/`, the audit rows each unit worked from in `fix-rows/`, the brief in `FIXBRIEF.md`,
and the test steps gathered in `CHECKLIST.md`.

- Reported: A (right-click menus), C (keyboard focus, second launch), D (bookmark star), E (location; macOS
  still needs the system-only setting and the "location is off" note), G (Return during composition), J03, J04,
  J07, J08, J09, J10, J16, J18 (puts the stop cause on hover only: not reachable by keyboard or screen reader,
  to be changed), J19, J20, J21, J22.
- Reported not fixed: F (GPU on Windows): cause narrowed, switches kept, logging added for one diagnostic run.
- Still being edited when `c453ed45` was made: B (prompt before a tab with unsaved work closes), J02 (Windows
  launch without a console), J06 (app link opened in a blank popup). Their files may be half-done.
- Never started: J05, J11, J12, J13, J14, J15, J17, J23, J24, J25.

## Next steps, in order

1. Build the whole tree on Windows and run all tests; build Linux in WSL with `tools/build-linux.sh` (it copies
   the working directory as it is); build macOS on a Mac. Fix what does not compile.
2. Run each item of `CHECKLIST.md` in the real window on each system and mark it seen or broken.
3. Finish B, J02, J06; start the units never started.
4. The reported macOS problem (typed text not visible in a page) is still unexplained and untested.

## On the Windows PC only (full paths)

Everything from the day is kept under `C:\Users\jeffr\projects\gormlin\.local-history\2026-11-13\`, a folder git
ignores:

- Audit findings report: `C:\Users\jeffr\projects\gormlin\.local-history\2026-11-13\audit\REPORT.md`
  (its rows: `...\audit\verified\`; the generator: `...\audit\make_report.py`)
- Record of false statements: `C:\Users\jeffr\projects\gormlin\.local-history\2026-11-13\record\RECORD.md`
  (data: `...\record\record.json`; readers' entries: `...\record\entries\`; the checker and compiler:
  `...\record\validate.py`, `...\record\compile.py`; reader brief: `...\record\BRIEF.md`)
- This checklist and the unit reports: `C:\Users\jeffr\projects\gormlin\.local-history\2026-11-13\handoff\`
- Fix work files and brief: `C:\Users\jeffr\projects\gormlin\.local-history\2026-11-13\tuesday\`
- Comment-only checker: `C:\Users\jeffr\projects\gormlin\.local-history\2026-11-13\codecheck\check.py`
- Build and test helpers: `C:\Users\jeffr\projects\gormlin\.local-history\2026-11-13\harness\`

The audit findings report and the record of false statements are not on any branch.
