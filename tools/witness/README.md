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
| `phone-retry` | phone view Retry while its connection is refused | reconnects; host log has ui event `bridge.runtime.restart` with `ui.who=Retry button`, cause and `ui.sent_after_reconnect_ms` |
| `goal-count-closed` | in-chat goal line Pause, Resume, Stop goal with the Goals panel closed | the closed Goals button's count follows each press; with `goals` in `--debug`, its reads are `current`, not `detail` |
| `dag-evidence` | Jobs tab, the finished run's row | the worker's command output is listed under LOGS & TRANSCRIPTS (`job-output-...json`, `exit 0`); host log has `run output evidence exported` for the run |
| `goal-move-background` | row "Run in background", then Goals "Move to this chat", then the job ends | the goal waits after the move, continues in the new chat when its job ends, no held child wake |

Timings printed are the host's own fields (`queue_ms`, `waited_ms`, `kill_ms`, `serve_ms`,
`save_ms`, `elapsed_ms`, `disposition`, `outcome`, `cause`) next to the client-side
`click_to_process_gone_ms` (the harness's monotonic clock) and `click_to_record_log_clock_ms`
(the record's own log time minus the click's wall time; marked INVALID when the wall clock
stepped meanwhile). The out folder also keeps `results.json`,
`mock-model.jsonl`, `gormlin.log.jsonl` (a copy of the host log) and `gormlin-stderr.log`.

The WSL wall clock steps backwards by 1-3 s, about every 30 s, during runs (seen in every run
on 2026-11-24; dmesg: "Time jumped backwards"). So a scenario never selects host log lines by their time: `ctx.log.mark()` takes
the log's byte length at the click and `ctx.log.after(mark)` returns only lines written after
it. Each scenario ends with a `clock:` line (steady, or how far the wall clock stepped against
the monotonic clock), and the run ends by listing every place the host log's time goes
backwards by more than 250 ms (a lower bound: a step during a quiet stretch of the log leaves
no backwards pair; the `clock:` lines catch it).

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

## Native extension and branding witness

1. Start the joined native build with INFO logging and open its Browser pane. Run
   `node tools/witness/browser-popup-fixture.mjs` from the worktree and copy the loopback URL it prints.
2. In Browser → Extensions → Add from folder, select `tools/witness/extension-create`.
   Click **Options** on **Extension creation witness**, then paste the loopback URL into the form.
3. Record the visible top-level windows. Click **Call chrome.tabs.create**. Select the new Browser
   tab titled **Extension witness: chrome.tabs.create** and record its `documentId`. Check the
   top-level window list for a separate Chromium window.
4. Return to the witness controls tab. Record the returned `tabId` and `windowId` and click
   **Verify original tab and window IDs**. Look for `PASS tabs IDs and fragment update`. Return to
   the target tab and check that the URL ends in `#verified` and still displays the recorded
   `documentId`.
5. Repeat with **Call chrome.windows.create** and **Verify original window and tab IDs**. Look for
   `PASS windows IDs and fragment update` and check the target's URL and `documentId` again.
6. On either target page, capture `jsUserAgent`, `jsBrands`, `userAgent` and `secChUa`. The JavaScript
   and HTTP User-Agent strings should end with `Chrome/<version> Safari/537.36 Gormlin/<version>`.
   Both brand lists should contain `Chromium` and `Gormlin Chromium`.
7. Match each click to one INFO decision receipt by the extension ID printed in the controls tab
   and `api=tabs` or `api=windows`. An adoption receipt should show `outcome=adopted` and identify the
   Browser tab. Capture the boot receipt for the applied UA and brands with the build version.
