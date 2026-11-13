# Unit C: focus and second launch

Nothing here was witnessed. Per the brief the app was not launched. These are code states: Windows code compiles and passes `go vet`; frontend `tsc` passes; Linux and macOS files are listed under "Not compiled here".

Checks run on Windows:
- `gocheck build` and `vet` of `./internal/browser/cef`, `./internal/shell` and `./internal/bridge`: clean.
- `./cmd/gormlin`: clean on the earlier pass. Re-check results are at the end.
- `gofmt -l` on every Go file I changed: nothing printed.
- `go test ./internal/bridge -run "UIEvent|ShellFocus"`: ok.
- `npx tsc --noEmit` in `frontend`: exit 0.

---

## Row 1: Second launch brings the window forward without changing its state (baseline--app-shell#6)

**State**
- Fixed in code on Windows, macOS and Linux, through the one shared path that a second launch, a notification click and a link from another app all use.
- Not witnessed on any system.

**Cause**
- `shellActivationFocus` called `sh.Restore()` (`cmd/gormlin/windowcontrol.go:19-31`). That maps to `g_window->restore` (`internal/browser/cef/shim_views_control.c`, action 3), and the Windows wrapper then waited for the state `normal` (`internal/shell/cef_windowstate_windows.go`).
- So a maximized window was un-maximized, and macOS full screen was ended.
- Nothing on this path activated or raised the window: no `activate`, `bring_to_top` or `SetForegroundWindow` call.

**Change**
- New `Shell.Raise()` (`internal/shell/window_raise.go`), backed by a new shim raise:
  - `internal/browser/cef/shim_views_raise.h` (new)
  - `internal/browser/cef/shim_views_raise.c` (new, Windows and Linux)
  - `internal/browser/cef/shim_views_raise_darwin.m` (new, macOS)
  - `internal/browser/cef/views_raise.go` (new: `Host.RaiseWindow`, `Host.WindowActive`)
- What the raise does:
  - It restores only a minimized window, which brings it back at its previous size, maximized included.
  - It shows a hidden window.
  - Windows and Linux then call `bring_to_top`. Windows also calls `SetForegroundWindow`, using the grant the launching process already gives, and reports a refusal. Then CEF `activate`.
  - macOS calls `unhide`, `deminiaturize` when minimized, `activateIgnoringOtherApps` and `orderFront`. It never calls Views `restore` (that ends full screen) or Views `activate` (that would make the shell key and take the keyboard from a page).
- `Raise` then reads the active state for up to 1 s. A window that was minimized is asked once more as soon as it is no longer minimized.
- `internal/shell/cef_windowstate_windows.go` and `internal/shell/cef_window_views.go`: a three-line `raiseHost` each.
- `cmd/gormlin/windowcontrol.go`: `shellActivationFocus` now calls `Raise`. The title-bar Restore button still uses `Restore`.
- `cmd/gormlin/activation.go`: a raise failure after a resolved notification click is now logged as `activation window not raised`. Before, it was logged as `activation not resolved` with `effect=notification_click_does_nothing`, which was false because the click had opened its target.
- `docs/manual/troubleshooting.md` ("Starting a second copy") and `docs/manual/install.md` ("Notification links"): updated.

**See it work**

Windows:
1. Start Gormlin and maximize it. Put Notepad in front of it.
2. Start Gormlin again, from the Start menu or by running `gormlin.exe` in a terminal.
3. Gormlin comes to the front still maximized, and its title bar is active.
4. Minimize it from maximized and start it again. It comes back maximized.
5. Make the window normal size and put it behind Notepad. Start it again. It comes to the front at the same size and position.
6. With Gormlin maximized and behind Notepad, click a Gormlin notification. Same result.

macOS:
1. Put Gormlin in full screen (green button). Click into a page text field and type something.
2. Press Cmd+Tab to Terminal and run `/Applications/Gormlin.app/Contents/MacOS/Gormlin`.
3. macOS switches to Gormlin's full-screen space. It is still full screen, and typing continues in that page field.
4. Leave full screen, press Cmd+M, and run the same command again. The window comes back from the Dock and Gormlin is the active app.
5. With Gormlin set as the default browser and in full screen, click a link in Mail or Notes. A tab opens, the window comes forward, and it stays full screen.

Linux:
1. Maximize Gormlin, put another window in front, and run `gormlin` again from a terminal. It comes forward maximized and focused.
2. Minimize it and run `gormlin` again. It comes back at its previous size and focused.

Log lines:
- `cef.views.window.raise` (module browser; `was_active`, `was_minimized`, `was_hidden`, `foreground_refused`).
- `shell.window.raise` (module shell; `state_before`, `state_after`, `active_after=true`, `asked_again_after_restore`, `waited_ms`). A failure is a WARN with `effect=the_window_may_not_have_come_forward` and the cause.
- `launch focus observed window_state=maximized` (module singleinstance).
- For a notification click: `alerts activation resolved window_focus=maximized`.
- For a link: `opened_tab` followed by `launch focus observed`.

**Not compiled here**
- `internal/browser/cef/shim_views_raise_darwin.m` (macOS).
- `internal/browser/cef/shim_views_raise.c`, Linux branch (the Windows branch compiled).
- `internal/shell/cef_window_views.go` (macOS and Linux).
- `internal/shell/window_raise.go` and `internal/browser/cef/views_raise.go` compiled for Windows only.

**Still open**
- macOS 14 and later decide activation cooperatively. When the launch comes from Terminal, the system may refuse `activateIgnoringOtherApps`, and the receipt then shows `active_after=false`. Nothing in the launching process can hand activation over, because Terminal, not that process, is the active app.
- Linux window managers that prevent focus stealing may mark the window urgent instead of raising it. Chromium sends `_NET_ACTIVE_WINDOW` as an "application" request.
- Windows: if the foreground grant from the launching process has lapsed (a slow toast activation), Windows flashes the taskbar button and the receipt shows `foreground_refused=true`.

---

## Row 2: Clicking into the app's controls takes the keyboard from the page (baseline--text-input#5)

**State**
- Linux: fixed in code, not compiled, not witnessed.
- Windows and macOS: unchanged. Both already take the keyboard natively on a shell click.

**Cause**
Two X rules were never handled on Linux:
- X focus stays on a page's own X window after the page is clicked. A click in the shell does not move it. Nothing on Linux ever took it back except the page-dialog path (`cmd/gormlin/browserjsdialog.go:136`).
- X delivers a key to the deepest window under the pointer that lies inside the focus window. The page X window is a child of the shell window (`internal/browser/cef/shim_content_create_linux.c:21,62`). So even with X focus on the shell, a key typed with the pointer resting over the page reached the page.

**Change**
- Shell click report:
  - `frontend/src/shell/useShellPointerClaim.ts` (new, Linux only) reports every trusted pointer press in the shell document as UI event `shell.pointer.down`. It is used from `frontend/src/shell/Layout.tsx`.
  - `internal/bridge/ui_event_pointer.go` (new), `internal/bridge/route_ui_event.go` and `internal/bridge/router_deps.go` (new `Deps.ShellPointerDown`) route the report. The bridge stamps the time the report reached the host.
- Release on that report:
  - `cmd/gormlin/browser_keyboard_return.go` (new) has `ShellPointerDown`. It calls the existing `PageFocusOwner(active, release)`.
  - It skips the release when the host gave a page the keyboard after that time, so a tab, bookmark or toolbar click that focuses a page keeps working.
  - `cmd/gormlin/browserfocus.go` records that time in `focusNativeTab`. `cmd/gormlin/browserwiring.go` has the one new field. `cmd/gormlin/window_normal.go` does the wiring.
- `internal/browser/cef/shim_linux_key_route.c` (new) handles both X rules:
  - `shim_linux_page_key_to_shell` is called from `on_pre_key_event` (`shim_keyboard.c`). When a page gets a key while X focus is on the application window and not inside that page, the key is sent to the shell browser (`send_key_event`) and the page never sees it.
  - A page that holds X focus itself keeps its keys, and so does a page an agent drives.
  - `shim_linux_shell_takes_keyboard` is called from `shim_focus` on the shell (`shim_input.c`), the same way macOS reclaims key status. Any shell focus request (Ctrl+L, dialogs, window activation) now moves X focus off a page.
- `internal/browser/cef/shim_linux_focus.c`: the release path records that the shell holds the keyboard (used by row 3).
- `docs/manual/keyboard.md`: new "Where typing goes" section.

**See it work** (Linux)
1. Open the Browser on a page with a text field. Click the field and type `abc`; it goes to the page.
2. Click the chat box and type `hello`. It appears in the chat box, and the page field still shows `abc`.
3. Move the pointer over the page without clicking and type `world`. It appears in the chat box.
4. Click the address bar and type a URL with the pointer over the page. It goes into the address bar. Press Enter; the page loads.
5. Click a field in that page and type. It goes to the page.
6. With the cursor in a page field, press Ctrl+L and type. It goes to the address bar.

Log lines:
- `browser page keyboard release decision=released focus_owner_before=page_view focus_owner_after=shell_or_other` (INFO receipt). The no-op decisions are DEBUG and show with `--debug=browser`.
- `browser keyboard return decision=page_keys_to_shell`, logged once when keys over the page start going to the shell.
- `decision=page_keys_to_page`, logged when that page holds the keyboard again.
- `decision=page_released`, logged when a shell focus request took X focus from a page (Ctrl+L).
- On failure: WARN `browser page keyboard release` with `effect=keys_may_still_reach_the_page`.

**Not compiled here**
- `internal/browser/cef/shim_linux_key_route.c`.
- Linux branches of `shim_keyboard.c`, `shim_input.c` and `shim_linux_focus.c`.

**Still open**
- Text composed by an input method (ibus, fcitx) while the pointer rests over a page that still has a focused text field might be committed to the page. Not witnessed either way.
- The release reaches the host over the bridge. A click into the page within those few milliseconds after a shell click could have its X focus taken back by that late release. This is rare, but possible.

---

## Row 3: Returning to the window gives the keyboard back (baseline--text-input#9)

**State**
- Fixed in code on Windows and Linux. Windows compiled; Linux not compiled. Not witnessed.
- macOS: unchanged. AppKit already gives key status back to the page window.

**Cause**
- On every activation, `shim_views_window_activation_changed` (`internal/browser/cef/shim_views_control.c`) focused the shell, and nothing recorded what held the keyboard on deactivation.
- Windows and Linux pages are native child windows, not Views overlays, so the overlay early-return never applied to them.

**Change**
- `internal/browser/cef/shim_window_return.c` and `shim_window_return.h` (new). On deactivation they record the page that held the keyboard:
  - Windows: `GetFocus()` is that page's window or a child of it.
  - Linux: X focus has already moved by then, so the page that last gained CEF focus is recorded, and cleared when the shell takes the keyboard.
- On reactivation, the page is asked back when it is still shown and the activation was not a click; a click decides where focus goes. Otherwise the shell is focused as before.
- Event `SHIM_EV_KEYBOARD_RETURN` (71):
  - `internal/browser/cef/keyboard_return.go` (new).
  - `events.go` has the field, decode and name. Its active-host block moved to `active_host.go` to keep the file at or below 300 lines.
- `internal/browser/cef/shim_linux_focus_handler.c` (new) is Linux's CEF focus handler. It only records which page got focus. It is installed in `shim_handlers.c`.
- `cmd/gormlin/browser_keyboard_return.go` and `browserstate_chrome.go` give the page the keyboard on the host's next turn, after Chromium's own activation focus, through `focusNativeTab` with reason `window_returned`.
  - That only happens when the tab is still the active one, the stage is visible and the operator owns input.
  - Otherwise the shell gets the keyboard, and the receipt names the cause.
- `cmd/gormlin/shellcefevents.go` logs the shell-side decisions.
- `internal/browser/cef/shell_event_observer.go` now forwards `EventShellFocusRequested` and the new event to the shell observer. It forwarded neither before, so the existing `shell.cef.focus.requested` line had never been logged.
- `docs/manual/keyboard.md`: updated.

**See it work** (Windows and Linux)
1. Click into a page's text field and type `ab`.
2. Alt+Tab to another app, then Alt+Tab back using only the keyboard. Type `cd`. It continues in the page field and the caret is there.
3. Click the chat box and type. Alt+Tab away and back, and type again. It goes to the chat box.
4. In a page, click a file input, then Cancel in the chooser, and type. It goes to the page field.
5. If a page opens a separate popup window, close it and type. It goes to the page field.
6. Click into a page field, then switch the stage to Board. Alt+Tab away and back. The keyboard goes to the app.
7. Click into a page field, Alt+Tab away, then come back by clicking the chat box. The chat box gets the keyboard.

Log lines:
- On leaving: `browser keyboard return decision=left_page`.
- On returning: `browser keyboard return decision=back_to_page outcome=page_focus_requested`, together with `browser native focus attempt reason=window_returned outcome=requested`.
- With the chat box: `shell.keyboard.return decision=left_shell`, then `decision=back_to_shell`, together with `shell.cef.focus.requested`.
- Board case: `outcome=shell_focused cause=stage_not_visible`.
- Click case: `decision=back_by_click`.
- Closed tab: `decision=page_gone`.

**Not compiled here**
- `internal/browser/cef/shim_linux_focus_handler.c`.
- Linux branch of `shim_window_return.c`.
- Linux branches of `shim_views_control.c` and `shim_handlers.c`.

**Still open**
- Linux: the window manager may set focus again after activation and override the restored page focus. Not witnessed.
- Windows: if Chromium's activation focus ever landed after the host's next turn, the shell would win. The receipt shows `outcome=page_focus_requested`, but no native readback confirms where focus actually ended.

---

## Re-check results

- The first re-vet of `./cmd/gormlin` failed on `browserwiring.go:114: undefined: tabCloseRequest`. That is another agent's in-flight tab-close edit, not this unit.
- Retried after a pause: `gocheck vet ./cmd/gormlin` exit 0.
- `./internal/browser/cef`, `./internal/shell` and `./internal/bridge` vet exit 0.
- `tsc` exit 0.
- Before anything is claimed on Linux or macOS, build there with `tools/build-linux.sh` and `tools/build-macos.sh`. Build every file listed under "Not compiled here" above.
