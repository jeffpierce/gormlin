# Unit B: Leave site? on tab close and on quit

Nothing here has been run in a window. The code compiles on Windows (`gocheck build` and `vet` for `./internal/browser/cef/...`, `./internal/bridge/...`, `./internal/tools/browser/...` and `./cmd/gormlin`, all exit 0). `gofmt -l` prints nothing for the changed Go files, and `npx tsc --noEmit` exits 0. The Linux and macOS files have not been compiled; they are listed below.

Commit c453ed45 (made by someone else while I worked) already holds most of this change. These files changed again after it and are still uncommitted: `internal/browser/cef/shim_page_close_windows.c`, `shim_content_close_windows.c`, `shim_content_close_windows.h`, `shim_views_control.c`, `page_close_windows.go`, `content_close_windows.go`.

## A fact from the CEF 156 headers that changes the fix

The second reader's Windows fix was: "detach and DestroyWindow only after CEF's DoClose says the page allowed it". That cannot work. In the SDK, `cef_browser_capi.h` close_browser says DoClose is called for "Alloy style only", and page tabs are created Chrome style (`shim_contexts.c:92`). For Chrome style, "the default behavior is to call the top-level window close handler once the browser is ready to be closed". For a WS_CHILD page that handler is the shell window, which gets a WM_CLOSE.

CEF's source (`chrome_browser_host_impl.cc`, master) shows how a Chrome-style close runs:
- `CloseBrowser(false)` goes to `TryCloseBrowser`.
- If the page has unload handlers, it dispatches beforeunload, which may show our "Leave this page?" dialog.
- If it has none, it calls `CloseBrowser(true)`.

So the Windows fix keys on CEF's own `is_ready_to_be_closed()` state, not on DoClose.

## Row 1: closing a tab with unsaved form data asks first (baseline--tabs-windows#30)

**State**
- Windows: fixed in code, not witnessed.
- Linux: fixed in code, not compiled here.
- macOS: the lane deadlock and the 10 s Cmd+W freeze are fixed in shared Go code, compiled only on Windows. The Mac C file is not compiled here.

**Cause**
- Windows: `shim_close_checked` (`shim_content_close_windows.c`) moved the page window off the shell, then called `close_browser(host, 1)`. A forced close skips beforeunload.
- Linux: `shim_close` → `shim_views_request_close` (`shim_views_control.c:71`) also called `close_browser(host, 1)`.
- All systems: `closeTab` (`browsertabs.go:130`) waited in `host.Close` for BeforeClose while holding `presentationMu`. From the bridge it waited inside a LaneCommand job, and the dialog answer was queued on that same lane. From a page-focused Cmd+W it waited on the event fan-out goroutine, which is the only thing that can deliver the dialog event. That is the macOS deadlock and the 10 s freeze.

**Change**
- New `Host.RequestClose` (`close_request.go`). It asks through the new `shim_close_ask` and returns without waiting. `Host.Close` stays as the forced close used for shutdown and cleanup.
- Windows (`shim_page_close_windows.c`, new):
  - `close_browser(host, 0)` is called while the page window stays in the shell.
  - A page counts as agreed when CEF reports `is_ready_to_be_closed()`. That is checked right after asking, when the shell gets WM_CLOSE (`shim_content_close_absorb_shell`), on a 100 ms timer on the close sink while asked pages wait, and when the page's slot retires.
  - Once it agrees, its window moves under the close sink and is destroyed on a posted message.
  - If the window left the shell other than at the shell's WM_CLOSE, a fenced shell expectation (`shim_content_close_left_shell`) absorbs any close notice CEF had already queued there, so that notice never closes the shell.
- Linux: `shim_close_ask` in `shim_view_ops_linux.c` calls `close_browser(host, 0)` for page tabs.
- macOS: `shim_close_ask` in `shim_view_ops_darwin.c` keeps the existing close through the page window's `can_close`, which already asks.
- Go wiring (new `browsertab_close.go`):
  - `closeTab` asks and returns. It no longer holds `presentationMu` across anything that waits.
  - The tab leaves the strip on BeforeClose (`routeBeforeClose`) or on the host's close acknowledgement, whichever comes first, through the same `reconcileClosedTabLocked`.
  - Stay ends the request and logs a declined close; the tab is kept.
- `closeOtherTabs` (`browserchrome.go`) asks every unpinned tab without waiting.
- The agent's `close_tab` (`browsertool_tabops.go`) waits at most 5 s and reports one of:
  - `done` when the tab closed
  - `pending` / `close_waits_on_dialog` when the page asks
  - `rejected` / `close_declined` on Stay
  - `pending` / `close_not_observed` otherwise.
  The tool description (`internal/tools/browser/family.go`) and the outcome comment (`tab_actions.go`) say this, and the tool-result row text is in `frontend/src/shell/browserToolResultFacts.ts`.
- New `browsertab_close_prompt.go`: a close prompt raised on a background tab makes that tab active (the shell only shows a dialog over its own tab). After one prompt is answered, the next waiting one is shown.
- `switchTab` (`browsertabs.go`) no longer fails when the tab it leaves is closing or already closed and cannot be hidden.
- `js_dialog_accept` and `js_dialog_dismiss` now run on LaneCancel (`internal/bridge/route_browsercontrol.go`).
- `shim_jsdialog.c` records which dialogs are a tab page's own leave prompt (not a reload, not a popup) and calls `shim_page_close_prompt_raised` and `shim_page_close_declined`.
- The `shim.h` comment now says what `shim_close` and `shim_close_ask` actually do.

**See it work (all systems)**

Test page: load
`data:text/html,<input><script>addEventListener('beforeunload',e=>{e.preventDefault();e.returnValue=''})</script>`
or any site with an unsaved form. Type in the field first: Chromium only lets a page ask after the person has typed or clicked in it.

1. Open two tabs, one with the test page. Click the test tab's close mark.
   - Expect "Leave this page?" with "Changes you made may not be saved.", **Leave** and **Stay**.
2. Press **Stay**.
   - Expect the tab to stay, with your typed text still there. Close it again and the dialog appears again.
3. Close it again and press **Leave**.
   - Expect the tab to go and the other tab to show.
4. Repeat with Ctrl+W (Cmd+W on a Mac) while focus is in the page, and with focus in the toolbar.
   - Expect the dialog at once, with no freeze.
5. While the dialog is up, send a chat message.
   - Expect it to go through. Then answer the dialog, and other Browser buttons work.
6. With the test page in a background tab, right-click another tab and choose **Close other tabs**.
   - Expect the test tab to come to the front with its dialog. Stay keeps it; Leave closes it.
7. Close a tab that has nothing typed in it.
   - Expect it to close at once, with no dialog.

Log lines that prove it:
- `browser tab close requested` with `decision=page_asked`
- `cef.close.asked`
- on Windows: `cef.close.page_asked`
- `browser js dialog raised` with `kind=beforeunload`
- `browser tab close waits on the page's prompt`
- `browser tab shown for its close prompt` (step 6)
- `dequeue-start` with `lane=cancel` for the answer
- `browser js dialog decided`
- Stay: `browser tab close declined` with `effect=tab_kept`
- Leave, on Windows: `cef.close.page_ready` with `window=moved_off_shell`, then `cef.close.page_window_destroyed` with `destroyed=true`, then `browser tab native close reconciled`, then `browser tab close observed`
- On Windows, the shell must not close. If a `cef.content.shell_close_passed` line appears during a tab close, the shell let a page's close notice through.
- Agent: `browser tool tab change` with `outcome=pending`, `error_code=close_waits_on_dialog`.

**Not compiled here**
- `internal/browser/cef/shim_view_ops_linux.c`
- `internal/browser/cef/shim_view_ops_darwin.c`

**Still open**
- **Windows is the riskiest part.** The old comment in `shim_content_close_windows.c` says a non-forced close of an embedded page "never completed", and the second reader rated Windows high risk. This change finishes a close from CEF's readiness state, at the four points listed under Change, so it does not depend on any single CEF notice. It must still be seen working: close with and without a handler, Stay, and Leave, and the logs must show which point finished each close.
- **Closing the last tab.** The last tab is never closed: it loads Home in place, and the Home load asks first. Stay keeps the page, but `recordLastTabClosed` has already run. The page gets a new tab identity, a closed-tab record, and is marked as an untouched Home tab. Not fixed.

## Row 2: Leave site? when closing a tab or quitting with unsaved work (baseline--page-capabilities#19)

**State**
- Tab close: as row 1.
- Quit on Windows: fixed in code, not witnessed.
- Quit on Linux: fixed in code, not compiled here.
- Quit on macOS: no change (it already asks).

**Cause**
- Windows: `shim_views_can_close` (`shim_views_control.c`) accepted the shell's close at once. Page tabs then died with the window, or were force-closed by `Host.Shutdown` (`pump.go`).
- Linux: `shim_linux_shell_can_close` held the shell's close, but drained the pages with the forced `shim_close` (`shim_linux_lifecycle.c`).
- Both: while the close was pending, `routeEvent` and `postState` dropped every event and post (`browserstate.go:13`, `:155`). A dialog raised then could not have been shown.

**Change**
- Windows quit (`shim_page_close_windows.c`):
  - `shim_quit_can_close` holds the shell's close while page tabs live and asks each one.
  - The last page tab to retire posts a resume that closes the shell again.
  - Stay cancels the quit (`shim_page_close_declined`).
  - The host's own shutdown close of the shell is exempt, so shutdown never waits on a prompt: `shim_quit_authorize`, called from `shim_views_request_close`, the same rule the Mac code keeps with `mac_shell_close_authorized`.
  - `page_close_windows.go` writes the receipts and sets `WindowClosePending` (`admission_windows.go`) while the quit waits.
- Linux quit:
  - `close_contents` now asks the pages instead of forcing them.
  - Two new phases in `close_observation_linux.go`: phase 9 reopens content admission when a page asks, so its tab can be shown and answered; phase 8 is Stay cancelling the quit.
  - `WindowClosePending` (`admission_linux.go`) stays true through the asking phase.
- Go wiring:
  - The new `browserWindowRetiring` (`browsertab_reconcile.go`) ends routing and posting only once the shell has accepted its close. `routeEvent`, `postState` and `resetJSDialog` use it.
  - Reconcile still keeps the tab session while a quit waits, so a completed quit restores every tab next time.
  - On a cancelled quit (`Host.WindowCloseCancelled`, watched from `browserstart.go`), `reconcileQuitCancelled` removes the tabs whose pages already closed. They go to Reopen closed tab. It also answers Stay on the other prompts that quit raised.
- `docs/manual/browser.md` describes the dialogs, tab close and quit as the app now handles them. The old text saying Gormlin has no dialog handling of its own was wrong and is replaced.

**See it work (Windows and Linux)**
1. Open three tabs: the test page with text typed in it (background), a plain page, and a Home tab (active). Close the Gormlin window (caption X, Alt+F4, or the titlebar ✕).
   - Expect the plain tab to close without asking, the test tab to come to the front with "Leave this page?", and the window to stay open.
2. Press **Stay**.
   - Expect Gormlin to stay open and usable, with the test tab and its text kept.
   - Reopen closed tab (Ctrl+Shift+T) brings back the plain tab, and the Home tab if it closed.
3. Quit again and press **Leave**.
   - Expect the window to close.
   - The next start restores the tabs that were open when you quit.
4. Quit with no page holding unsaved work.
   - Expect the window to close at once.

Log lines, Windows:
- `cef.quit.waits_on_pages` with the page tab count
- `cef.close.page_asked` with `for_quit=true`
- `cef.quit.page_asks`
- `browser tab close waits on the page's prompt` with `for_quit=true`
- Stay: `cef.quit.cancelled` with `cause=person_chose_stay`, then `browser quit cancelled` with `tabs_closed_during_quit`
- Leave: `cef.quit.resume_posted`, `cef.quit.resumed` with `disposition=shell_close_requested`, `cef.quit.accepted` with `waited_on_pages=true`, then `cef.views.window.closing`

Log lines, Linux:
- `cef.views.close_deferred`
- `cef.views.close_waits_on_page_prompt`
- Stay: `cef.views.close_cancelled`, then `browser quit cancelled`
- Leave: `cef.views.close_resume_posted`, `cef.views.close_resume_executed`, `cef.views.close_accepted`

macOS: unchanged. Cmd+Q still asks through AppKit (`browser.app.quit_cancelled` on Stay).

**Not compiled here**
- `internal/browser/cef/shim_linux_lifecycle.c`
- `internal/browser/cef/admission_linux.go`
- `internal/browser/cef/host_linux.go`
- `internal/browser/cef/close_observation_linux.go`
- `internal/browser/cef/shim_view_ops_linux.c`
- `internal/browser/cef/shim_view_ops_darwin.c`

**Still open**
- **Stay keeps fewer tabs than in Chrome.** CEF has no step that asks a page without also closing it. So on a quit, tabs whose pages had nothing to lose close before the person answers the page that asks. Chrome keeps every tab when a quit is cancelled; here those tabs end up in Reopen closed tab. The manual says so.
- **Linux content work during a quit.** On Linux, once a page asks during a quit, content admission is reopened (phase 9) while other pages may still be closing. A content command for a page mid-teardown could fail while the person decides. Only a Linux run can show whether that matters.
- **Shutdown without the person.** A shutdown the person did not start (a signal, or a failed start) still force-closes pages without asking, as before.
- **No new tests.** The failures here come from reading the code; none were demonstrated.
