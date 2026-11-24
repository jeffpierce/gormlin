# Linux witness harness (WSL)

Drives the real Gormlin UI controls in the Linux build and prints the host log's timings for
each press. Everything is scratch: its own data root under the WSL home, loopback only, a
scripted local model, no credentials, nothing of the Windows install or its data is touched.

```
wsl -d Ubuntu -- sh tools/build-linux.sh          # once per source change; prints the package dir
wsl -d Ubuntu -- sh tools/witness/setup.sh        # once: Playwright Chromium in ~/gormlin-witness-tools
wsl -d Ubuntu -- node tools/witness/ui-controls.mjs                 # all scenarios
wsl -d Ubuntu -- node tools/witness/ui-controls.mjs --scenarios stop,dag-stop
```

(Run from the repo or worktree root; under WSL a Windows path is `/mnt/c/...`.)
Flags: `--pkg <dir>` (default: the newest `~/.cache/gormlin-linux-build-*/package/Gormlin`),
`--out <dir>` (default `~/gormlin-witness-out/<time>`), `--data-root <dir>` (default
`~/.gormlin-witness`, wiped each run unless `--keep-data`; the name must contain "witness" or
"scratch"), `--port` (default: a free port the OS picks; WSL here uses mirrored networking, so
127.0.0.1 is shared with Windows and no fixed port is used), `--app-args` (default
`--debug=bridge,dag --log-level=info`: the DAG and bridge route lines are debug-gated, and the
default WARN level would hide the INFO receipts the harness waits for).
Scenario `compact-in-place` sends `/compact`-style work through the mock (`WITNESS_COMPACT`) and
checks that the same chat continues and the next request carries the handoff, not the old history.

## What runs

* **Xvfb** on a free display from `:90` (not WSLg: nothing appears on the operator's desktop).
  WSLg mounts `/tmp/.X11-unix` read-only, so `Xvfb -displayfd` fails; an explicit display number
  works over the abstract socket.
* **The Linux CEF build** with `--data-root`, `--remote-listen 127.0.0.1:<port>`; the harness
  waits for the `host-ready` window receipt and `remote listener serving` in the jsonl log.
* **mock-model.mjs**: an OpenAI-compatible server on a free loopback port. The harness adds it
  through first-run setup (Custom host, "No price: runs on this computer") and picks
  `witness-model`, so a turn needs no provider credentials. The prompt picks the behaviour:
  `WITNESS_EXEC n` (an exec tool call running `sleep n`), `WITNESS_DAG n` (loads the `dag` tool,
  submits a one-task run whose worker sleeps n), `WITNESS_GOAL n` (in a goal objective),
  `WITNESS_SLOW n` (a slowly streamed text reply, not used by a scenario yet).
* **Playwright headless Chromium** opens the remote view (the same React bundle over `/lan/ws`)
  and clicks the real buttons. Screenshots go to the out folder, one per step.

## Scenarios (each prints its host log lines and client-measured timings)

| name | control pressed | proves |
| --- | --- | --- |
| `stop` | composer Stop | exec child killed, composer idle |
| `background` | row "Run in background" | process keeps running, turn continues |
| `send-now` | composer "Send now" | running turn interrupted, follow-up delivered |
| `dag-stop` | Board run row Stop | DAG run cancelled, worker exec killed |
| `dag-stop-all` | Board run detail "Stop all" | same |
| `dag-stop-jobs` | Jobs tab "Stop DAG" | same |
| `dag-cancel-task` | Jobs tab task "Cancel task" | task cancelled, worker exec killed |
| `goal-pause-resume` | Goals panel Pause, Resume, Stop goal | goal control receipts, exec killed on Stop |

Timings printed are the host's own fields (`queue_ms`, `waited_ms`, `kill_ms`, `serve_ms`,
`save_ms`, `elapsed_ms`, `disposition`, `outcome`, `cause`) next to the client-side
`click_to_process_gone_ms` / `click_to_record_ms`. The out folder also keeps `results.json`,
`mock-model.jsonl`, `gormlin.log.jsonl` (a copy of the host log) and `gormlin-stderr.log`.

## What this cannot witness

* Real providers: no Claude/OpenAI/Gemini credential exists in WSL (and none is copied in), so
  model behaviour, streaming quality, billing lanes and a stop during a real provider stream are
  not exercised. `WITNESS_SLOW` exists in the mock for a Stop-during-stream scenario; none is
  written yet.
* The native window: the CEF shell runs on Xvfb but the harness drives the remote view, not the
  shell's own page (no keyboard/focus/IME paths, no Windows-only code such as the job object).
* Windows process semantics (process groups, `kill_ms` on a real Windows tree) and the packaged
  Windows app's behaviour.
* The Graph canvas has no size in a headless page, so task selection uses the Table view.
