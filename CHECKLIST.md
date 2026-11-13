# What to check, by fix unit

Every item below is **not seen**: the code was written and compiled on Windows by its unit; nothing was run in the app. Steps are each unit's own.

## A-context-menus

- **State**: fixed in code on Windows, macOS and Linux; compiled on Windows only. Not seen in a window.

**See it work** (each system): open any web page (for example https://example.com), follow one link so Back is
  live, right-click empty page space. The menu shows **Back**, **Forward**, **Reload**, a separator, **View page
  source**, a separator, **Gormlin Home**. Click **Back**: the previous page loads; **Forward** returns; **Reload**
  reloads. Chrome shows no Stop item on its page menu; if Chrome offers `IDC_STOP` while loading it is kept.
  Logs: `cef.context_menu.policy` with `context_kind_name=browser`, `kept_ids` containing `33000,33001,33002` and
  `35002`, `added_ids` `[26504]`. Back/Forward/Reload then appear as ordinary navigation (`cef.event` kinds
  `loading_state`/`address`, `browser history address observed`). On macOS Reload is routed by Chrome's command layer
  to the shortcut table (`shim_mac_command_darwin.m`), so it may also log `browser keyboard shortcut key=R
  action=reload`.
- **Not compiled here**: none of these files are OS-specific, but the macOS and Linux builds compile them against
  their own CEF SDK headers; build there before claiming those systems.
- **Still open**: nothing beyond the window check.

## Row baseline--pointer#5: right-click on selected text (Copy, Search the web)

- **State**: fixed in code on Windows, macOS and Linux; compiled on Windows only. Not seen in a window.
- **Cause**: `IDC_CONTENT_CONTEXT_COPY` (50150) was not in the page allow list (same filter as above), and
  `shim_context_menu_add_gormlin_items` added no search item even though `has_selection` was recorded. Chrome's own
  `IDC_CONTENT_CONTEXT_SEARCHWEBFOR` would open its tab in the hidden Chrome window and names Chrome's engine, not the
  one set in Admin.
- **Change**:
  - `internal/browser/cef/shim_context_menu_filter.c`: Copy kept; new `add_search_item` inserts Gormlin's
    **Search the web for “…”** (id 26510) right after Copy for page text, or first among Gormlin's items for a
    selection in a text field. No item when the selection has no visible characters.
  - `internal/browser/cef/shim_context_menu_search.c` / `.h` (new): builds the label like Chrome's: whitespace
    collapsed, trimmed, cut at 50 characters with an ellipsis, `&` doubled so it shows as itself.
  - `internal/browser/cef/shim_context_menu.c`: the item's command sends the whole selection to Go as
    `SHIM_EV_CONTEXT_SEARCH_SELECTION` (27, `shim_context_menu_api.h`); returns handled.
  - `internal/browser/cef/context_menu_tab.go` (new): `EventContextSearchSelection`, `EventContextViewSource` and their
    log names; `events.go` default branch now asks `kindNamedElsewhere` (keeps the popup names).
  - `internal/browser/cef/context_menu.go`: command names `search_selection`, `view_page_source`; cause
    `page_address_or_selection_unavailable`.
  - `cmd/gormlin/browser_context_tab.go` (new): `searchSelectionURL` (configured prefix + the selection, whitespace
    collapsed, escaped as the address bar does) and `openContextMenuItemTab`.
  - `cmd/gormlin/browser_context_link.go`: the human-owner, active-tab, goroutine and receipt logic of "Open link in
    new tab" is now `openPageMenuTab`, shared by the three page-menu tab items. Its receipts are renamed
    `browser context menu tab refused|failed|opened` with an `item` field.
  - `cmd/gormlin/browserstate.go`: routes the two new event kinds. `cmd/gormlin/browservisibility.go`: causes
    `view_source`, `search_selection`. `cmd/gormlin/browserwiring.go` + `cmd/gormlin/window_normal_browser.go`: a
    `searchPrefix` reader of the live config's `BrowserSearchURLPrefix`.
- **See it work** (each system): on a normal page select a few words (include a line break and an `&` once), right-
  click the selection. The menu shows **Copy**, then **Search the web for “words…”** (one line, `&` shown once,
  long selections end with `…`), then **Gormlin Home**. **Copy** puts the text on the clipboard (paste it into the
  chat box). **Search the web for** opens a new foreground tab on the Admin search engine (default Google) with the
  selection as the query. Repeat inside a text field with a selection: the field's edit items come first and the
  search item sits after the separator. Repeat in a secure tab: the search opens a secure tab (lock icon); if reach
  is restricted the tab shows the usual "Blocked in secure tab" notice. Logs: `cef.context_menu.policy`
  `has_selection=true`, `kept_ids` containing `50150`, `added_ids` containing `26510`; on click
  `cef.context_menu.command command=search_selection decision=performed cause=host_event_queued`, `cef.event
  kind=context_search_selection`, `browser context menu tab opened item=search_selection` with `url` = the engine's
  origin only (the selected text is never logged), `secure`, `tab_id`.
- **Not compiled here**: as row 4 (shared files, macOS/Linux builds needed).
- **Still open**: the label says "the web", not the engine's name, because the menu is built in C without the
  config; Chrome's "Go to <address>" for a selected URL is not offered (the search item handles that text).

## Row baseline--pointer#6: right-click in a text field (Undo ... Add to dictionary)

- **State**: fixed in code on Windows, macOS and Linux; compiled on Windows only. Not seen in a window.
- **Cause**: same filter: `IDC_CONTENT_CONTEXT_UNDO/REDO/CUT/COPY/PASTE/PASTE_AND_MATCH_STYLE/DELETE/SELECTALL`
  (50150-50157), `IDC_SPELLCHECK_SUGGESTION_0..4` (41000-41004) and `IDC_SPELLCHECK_ADD_TO_DICTIONARY` (41110) were
  not accepted for page kinds, so the field menu was only "Gormlin Home".
- **Change**: `internal/browser/cef/shim_context_menu_filter.c` (`chrome_page_command`).
- **See it work** (each system): in a page text field (for example a search box), type `helo wrld`, select `wrld`,
  right-click it. The menu shows Chrome's spelling suggestions (for example **world**) and **Add to dictionary**,
  then **Undo**, **Redo**, **Cut**, **Copy**, **Paste**, **Paste as plain text** (Paste and Match Style on a Mac),
  **Select all** (and **Delete** where Chrome offers it), then **Search the web for “wrld”** and **Gormlin Home**.
  Pick a suggestion: the word is replaced. **Cut** / **Paste** / **Undo** act on the field. Logs:
  `cef.context_menu.policy editable=true`, `kept_ids` containing `50150..50157` that Chrome offered, `41000`-range
  ids and `41110`; `removed_ids` lists the submenu ids (`57329` Spell check, `57328` Writing direction on macOS).
- **Not compiled here**: as row 4.
- **Still open**: the Spell check and Writing direction **submenus** stay removed (removed by type, as before); the
  readers marked keeping them as the project lead's call. Chrome's **Emoji** item in fields is also not kept (not
  listed in this row).

## Row baseline--navigation#31: view-source (typed, Ctrl+U / Cmd+Option+U, menu View page source)

- **State**: fixed in code on Windows, macOS and Linux (typed path was already fixed in `a305cebd`); compiled on
  Windows only; the macOS command file was not compiled. Not seen in a window.
- **Cause**: the menu's `IDC_VIEW_SOURCE` was removed by the filter, and run as Chrome's own command it would open in
  the page's hidden Chrome window. No Gormlin table had Ctrl+U (`shim_keyboard.c`, `browserkeyboard.go`) and on macOS
  `on_pre_key_event` skips Option chords (`shim_keyboard.c:84`); Chrome's `IDC_VIEW_SOURCE` command kept Chrome's
  default (`shim_zoom_command.c`).
- **Change**:
  - Menu: `shim_context_menu_filter.c` keeps Chrome's **View page source** (Chrome decides when it shows and is
    enabled); `shim_context_menu.c` handles `IDC_VIEW_SOURCE` in `on_context_menu_command` (which CEF calls before
    Chrome runs the command) and sends the page address as `SHIM_EV_CONTEXT_VIEW_SOURCE` (26); Go opens
    `view-source:<page>` in a new foreground tab (`openContextMenuItemTab` -> `openPageMenuTab`), secure for a secure
    tab.
  - Keyboard, focus in the page: `shim_keyboard.c` `on_key_event` (after the page left the key unhandled, so an
    editor's Ctrl+U underline still works) emits Ctrl+U on Windows/Linux, Cmd+Option+U on macOS;
    `browser_context_tab.go` `viewSourceKeyAction` maps it to `view_source` (hooked into `keyboardAction` in
    `browserkeyboard.go`); `browserkeyboard_chrome.go` `runChromeShortcut` calls `viewTabSource`.
  - Chrome's own command, wherever it fires: `shim_zoom_command.c` (Windows/Linux) turns `IDC_VIEW_SOURCE` into the
    Ctrl+U event; `shim_mac_command_darwin.m` turns it into Cmd+Option+U.
  - Keyboard, focus in the Browser toolbar or a panel: `frontend/src/browser/useBrowserChromeKeys.ts` sends
    `new_tab` (or `new_secure_tab` for a secure page) with `view-source:<active tab url>`, matching the key by
    position (`KeyU`) because Option+U is a dead key on a Mac.
  - Manual: `docs/manual/browser.md` (new "Right-clicking a page" section), `docs/manual/keyboard.md` (Ctrl+U row,
    macOS note).
- **See it work**:
  - Windows / Linux: open https://example.com, right-click empty space, **View page source**: a new tab opens on
    `view-source:https://example.com/` showing the HTML, and becomes the active tab. Back on the page, click into
    the page body and press **Ctrl+U**: the same. Click into the address bar and press **Ctrl+U**: the same. In a
    rich editor that underlines (for example a Google Docs document), Ctrl+U underlines and opens no tab. On a
    `view-source:` tab, Ctrl+U does nothing (Chrome hides/disables the menu item there).
  - macOS: the same steps with **Cmd+Option+U**.
  - Secure tab: the source opens in a secure tab.
  - Logs: menu path `cef.context_menu.policy kept_ids` containing `35002`; on click
    `cef.context_menu.command command=view_page_source decision=performed cause=host_event_queued`,
    `cef.event kind=context_view_source`, `browser context menu tab opened item=view_source` (`url` = page address,
    origin only for a secure tab). Page-focus key: `cef.event kind=keyboard`, `browser keyboard shortcut key=U
    action=view_source outcome=forwarded`, `browser view source tab opened` (or `browser view source refused
    reason=page_is_already_source`). Toolbar key: the host's `new_tab` control (`browser tab owner inherited` for the
    new tab) and the frontend's control receipt.
- **Not compiled here**: `internal/browser/cef/shim_mac_command_darwin.m`; the `__APPLE__` branch of
  `view_source_chord` in `internal/browser/cef/shim_keyboard.c`. Read twice; build on macOS before claiming it.
- **Still open**: none known in code. Whether Chrome's command layer on macOS ever raises `IDC_VIEW_SOURCE` for
  Cmd+Option+U is unverified; the page path does not depend on it (`on_key_event` takes the chord first).

## Checks run here

- `gocheck.ps1 -C <repo> build ./internal/browser/cef/... ./cmd/gormlin`: exit 0 on the current tree (compiles the
  Windows C shims and links `cmd/gormlin`). Two intermediate runs failed in files this unit did not touch
  (`shim_page_close_*` link symbols, `internal/browser/dom`, `internal/bridge/route_policy_parks.go`) while other
  agents were mid-edit; the final run is clean.
- `gocheck.ps1 ... vet ./internal/browser/cef`: exit 0.
- `gofmt -l` on every Go file changed: no output.
- `frontend: npx tsc --noEmit`: exit 0.
- No wire type changed; wiregen not needed. No tests added (nothing demonstrated to guard yet).

## All files changed or created

- `internal/browser/cef/shim_context_menu_filter.c`, `internal/browser/cef/shim_context_menu.c`,
  `internal/browser/cef/shim_context_menu_api.h`, `internal/browser/cef/shim_keyboard.c`,
  `internal/browser/cef/shim_zoom_command.c`, `internal/browser/cef/shim_mac_command_darwin.m`,
  `internal/browser/cef/context_menu.go`, `internal/browser/cef/events.go`
- new: `internal/browser/cef/shim_context_menu_search.c`, `internal/browser/cef/shim_context_menu_search.h`,
  `internal/browser/cef/context_menu_tab.go`, `cmd/gormlin/browser_context_tab.go`
- `cmd/gormlin/browser_context_link.go`, `cmd/gormlin/browserstate.go`, `cmd/gormlin/browservisibility.go`,
  `cmd/gormlin/browserwiring.go`, `cmd/gormlin/window_normal_browser.go`, `cmd/gormlin/browserkeyboard.go`,
  `cmd/gormlin/browserkeyboard_chrome.go`
- `frontend/src/browser/useBrowserChromeKeys.ts`
- `docs/manual/browser.md`, `docs/manual/keyboard.md`

## Notes for whoever joins this

- Event kinds 26 and 27 are new C/Go codes (`shim_context_menu_api.h`, `context_menu_tab.go`); another agent
  added `EventKeyboardReturn` = 71, no clash.
- `events.go` is at exactly 300 lines; the new names live in `context_menu_tab.go` via `kindNamedElsewhere`, which
  also keeps the popup names.
- The "Open link in new tab" receipts changed name (`browser context link ...` became `browser context menu tab
  ...` with `item=context_menu_link`); no code or test read the old names.

## C-focus-and-second-launch

## Row 1: Second launch brings the window forward without changing its state (baseline--app-shell#6)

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

## D-bookmark-star

## State

## See it work

The steps are the same on Windows, macOS and Linux; on a Mac use Cmd instead of Ctrl.

You need a profile with more than 100 bookmarks, where page P was bookmarked before the newest 100. The Bookmarks list (Ctrl+Shift+O) must not show P.

1. Open P in a normal tab.
   - **Must appear:** the star is filled and labelled **Remove bookmark**.
   - **Log:** `browser tab bookmark read` with `bookmarked=true`, `star_changed=true`, `cause=navigation_commit` or `active_tab_address_unread`.
2. Click in the page and press Ctrl+D.
   - **Must appear:** the star stays filled, and P is still bookmarked after a restart.
   - **Log:** `browser bookmark kept` with `cause=already_bookmarked`, then `browser bookmark page` with `source=page_key` and `outcome=kept_existing`.
3. Click the address bar and press Ctrl+D.
   - **Log:** the same, with `source=browser_chrome`.
4. Click the filled star.
   - **Must appear:** the star empties, and the label becomes **Bookmark current page**.
   - **Log:** `browser bookmark removed`, then `browser bookmark star cleared` with `tabs_unstarred` ≥ 1.
5. Click the empty star.
   - **Must appear:** the star fills, and P is at the top of the Bookmarks list.
   - **Log:** `browser bookmark added`, then `browser bookmark page` with `outcome=added`.
6. Open an address with `&` in it, for example a search results page. Bookmark it, then reload or leave and come back.
   - **Must appear:** the star is filled, and Ctrl+D again keeps it. The list does not get a second copy.
7. In a secure tab, the star never lights.
   - **Log:** Ctrl+D there logs the existing secure-store refusal.
8. Open P in two tabs and remove it with the star in one, then switch to the other.
   - **Must appear:** the star is empty there too.

`browser tab bookmark read` logs at info only when the star changes, otherwise at debug (`--debug=browser`). A failed read is a warning with `effect=star_unlit_for_this_address`.

## E-location-linux

## State

## See it work

Test page: any page that asks for a position. For example, https://www.openstreetmap.org, then the "Show My Location" button on the map; or the MDN Geolocation API live example.

**Linux (GNOME or any desktop running xdg-desktop-portal and GeoClue):**

1. Start the new build. The `cef.host.start` line must carry `location_provider=enable-features=LocationProviderManager:LocationProviderManagerMode/PlatformOnly`.
2. In Settings > Privacy, turn **Location Services** on. Open the test page and ask for the position.
3. The bar reads "**openstreetmap.org** wants to know your location." Click **Allow once**. The map must centre on where you are, and GNOME's top bar shows the location-in-use icon.
   - Logs: `browser page permission awaiting operator` (permissions `[location]`); `browser page location system check` with `system_location=available` and `cause=geoclue_running` or `geoclue_activatable`; `browser page permission decided` with `action=page_permission_allow_once`.
4. **Failure:** turn Location Services off and open the page in a new tab (Allow once ends when the page navigates). Ask again. Under the buttons the prompt must say "Location is turned off for apps in your system settings, so the site will get no location even if you allow it." There is no button on Linux.
   - Log: `browser page location unavailable from system` with `system_location=off`, `cause=portal_location_services_disabled`, `effect=site_gets_no_position_after_allow; prompt_notes_it`.
5. **Recovery:** turn Location Services back on, reload, ask again, click Allow. You get a position.
6. **Missing service:** on a desktop without xdg-desktop-portal or GeoClue, the note reads "This computer has no location service running for apps ...".
   - Log `cause` is `portal_not_running`, `portal_has_no_location` or `geoclue_not_installed`.

**Windows:**

1. In Settings > Privacy & security > Location, turn on Location services and "Let desktop apps access your location". Ask for the position on the test page and click **Allow once**. You get a position.
   - Log: `browser page location system check` with `system_location=available`, `cause=allowed`.
2. **Failure:** turn "Let desktop apps access your location" off, reload, and ask again. The prompt shows the note and an **Open location settings** button.
   - Log: `browser page location unavailable from system` with `cause=denied_by_user` (or `denied_by_system` when Location services itself is off) and `settings_page=true`.
3. Click **Open location settings**. Windows Settings opens on the Location page.
   - Log: `browser location settings opened`. On failure: `browser location settings open failed` with `effect=system_settings_not_shown`.
4. **Recovery:** turn the setting on, come back and click **Allow once**. You get a position.

**macOS:** behaviour is unchanged. Allow, then macOS's own Location Services prompt for Gormlin, then a position.
- Log: `browser page location system check` with `system_location=not_checked`.

## F-gpu-windows

## State

## See it work (current build, switches kept)

The behaviour is unchanged for users. The new evidence can be checked in a normal Windows build:

1. Start Gormlin and open any page in the Browser.
2. In `logs\gormlin.log.jsonl`:
   - `cef.gpu_process.launch` with `receipt=true launch=1` and the GPU mode switches.
   - `cef.host.windows_version`. With today's manifest it is expected to be a WARN showing `windows_version_seen_by_engine=6.2.9200` and the real `windows_version`.
   - No `cef.gpu_process.relaunch`.
3. In `logs\cef.log`: one `INFO:gormlin_child_crash ... recorder=installed log_file=open` line per helper process (GPU, renderer, utility), and no `ERROR:gormlin_child_crash` line.

Log names: `cef.gpu_process.launch`, `cef.gpu_process.relaunch`, `cef.child_process.launch` (`--debug=browser`), `cef.host.windows_version`, `gormlin_child_crash` (in cef.log).

## G-ime-return

## State

## See it work

### macOS (the broken system)

Add an input method: System Settings > Keyboard > Input Sources > + > Japanese – Romaji. Switch to it with Ctrl+Space.

Turn on debug for module `ui.events` (`--debug=ui.events` at launch, or in Diagnostics > Debug modules).

1. **Chat box.** Type `nihongo` until the underlined にほんご shows, then press Return.
   - Must see: the text is accepted and stays in the box, nothing is sent, and the transcript is unchanged.
   - Press Return again: it sends.
   - Type `ka`, then press Esc: the composition is cancelled. With a reply running and an otherwise empty box, that Esc must not stop the reply.
2. **Slash menu.** In ABC mode, type `/` so the list opens. Switch to Japanese and type `ko`.
   - Return accepts こ; no command runs or is inserted.
   - Press Space to open the candidate list. The arrow keys move the candidate, not the slash highlight.
3. **Quick Actions.** Press Cmd+Shift+P and type `ope` (おぺ).
   - Return accepts; no action runs and the dialog stays open.
   - Esc while composing cancels the composition; the dialog stays open.
4. **Address bar.** Press Cmd+L and type `kensaku` (けんさく).
   - Return accepts. There is no navigation and no search, and the suggestion list stays.
   - A second Return searches.
   - Esc while composing keeps the draft.
5. **Find in page.** Press Cmd+F on any page and type Japanese.
   - Return accepts; the "n of m" count does not step.
   - Esc while composing leaves the find bar open.
6. **Page prompt dialog.** Open `data:text/html,<button onclick="prompt('name')">go</button>`, click **go**, and type Japanese in "Your answer".
   - Return accepts and the dialog stays.
   - A second Return answers OK.
7. **Memory Bank** (Admin > Memory). In each of the Find, Recall and Similarity boxes, Return while composing runs no search.
8. **Esc owners.** Type Japanese and press Esc while composing in each place below. Each must stay open:
   - the conversation picker search (Cmd+K)
   - a conversation rename in the picker (the rename also stays)
   - the Goals panel's Objective box (the panel and draft stay)
   - the Bookmarks filter (Cmd+Shift+O)
   - the model chip's search box (Down also stays in the box)
   - the Help search (F1; the query stays)
   - Request changes / Reject dialogs in review
9. **Forms.** I did not change any form. Check one: rename a conversation, type Japanese and press Return. It must accept the text, not save the name.

Log lines that prove it: `text_field.key.input_method` (module `ui.events`, level debug). It carries:
- `ui.field`: one of `composer`, `quick_actions`, `address_bar`, `find_bar`, `js_dialog`, `memory_recall`, `memory_similarity`, `memory_find`, `hold_reply`, `modal`, `app_escape`, `conversation_picker`, `model_search`, `goals_panel`, `worker_roster`, `bookmarks_panel`, `browser_panels` or `help_search`
- `ui.key` (Enter, Escape…)
- `ui.decision=left_to_input_method`
- `ui.is_composing`
- `ui.key_code`

The same entry also appears in the in-app diagnostic ring. A Return after the text is accepted logs no such line, and the usual send or search receipts follow it.

### Windows and Linux

Use Microsoft IME Japanese on Windows, or IBus/Fcitx with Mozc on Linux, and repeat steps 1, 3, 4 and 6.
- Must see the same results as on macOS. This is the behaviour before the change, so it confirms there is no regression.
- `text_field.key.input_method` normally does not appear on these systems, because the key arrives named `Process`, which is not a field action key.

## J03

State reached: edited and built on Windows. Existing tests pass for every package I changed. The app was not launched, so none of the three rows has been seen working in the real window.

**See it work** (any system; account "Ollama - cloud via local", Ollama app signed in):
  1. Cloud on, choose a cloud model, send "hi". A reply streams. Log: INFO `ollama relay cloud status observed` with `observation=cloud_enabled decision=send_continues`, then `ollama request dispatch`.
  2. Turn cloud models off in the Ollama app's settings and send again. The chat shows "Ollama cloud features are turned off in the Ollama app on this computer. Nothing was sent. ...". Log: `observation=cloud_disabled decision=send_refused`, then `ollama request refused before sending` with `reason=relay_cloud_disabled request_sent=false`.
  3. Quit the Ollama app and send. The chat shows "Gormlin could not reach the Ollama app at 127.0.0.1:11434, which relays Ollama cloud: the connection was refused. Nothing was sent. Start the Ollama app, then send again." Log: `observation=unreachable decision=send_refused`, and WARN `ollama request refused before sending` with `transport_kind=connection_refused`.
  4. The advisory path needs a status read that fails after connecting, for example an Ollama build whose `/api/status` answers 404 or 500, or omits `cloud.disabled`. The turn is sent. Log: WARN `ollama relay cloud status unavailable` with `cause` (for example `http_status_404`) and `effect` "the turn is sent; if cloud is off in the Ollama app, the app's own error is shown". It warns once per binding, and repeats go to DEBUG. Before this change the same turn was refused with "Gormlin could not read the Ollama app's cloud status".
- **Not compiled here**: none.
- **Still open**:
  - Step 4 needs a daemon that fails the status read, and I had none to drive.
  - No regression test was added: the failure came from reading the code, not from a witnessed run.

## bugs--bugs-5#15: stop reason not kept with usage

- **State**: fixed in code on Windows, macOS and Linux. Not yet seen in the real window.
- **Cause**: `internal/message/usage.go:274` built `seam.UsageAttemptResult` without `result.StopReason`, which it reads two lines earlier (:258). `seam.UsageAttemptResult` (`internal/seam/usage.go`), `seam.UsageAttemptView` (`internal/seam/usage_query.go`) and the usage line (`internal/usagelog/line.go` `Request`) had no field for it. So only the Ollama adapter's own log line (`ollama/adapter.go:185`) recorded it.
- **Change**:
  - `internal/seam/usage.go`: `UsageAttemptResult.StopReason` (`stop_reason,omitempty`).
  - `internal/seam/usage_query.go`: `UsageAttemptView.StopReason`.
  - `internal/message/usage.go`: sets it from `result.StopReason`.
  - `internal/usage/effect.go`: `finish` stores it, and the `usage: attempt finalized` receipt logs `stop_reason`.
  - `internal/usagelog/line.go`: `Request.StopReason` (`stop_reason,omitempty`).
  - `internal/usage/line.go`: `lineFor` writes it, and `stateFromLine` reads it back after a restart.
  - `frontend/src/bridge/generated/usage.gen.ts`: regenerated (`stop_reason?: StopReason`).
  - `docs/manual/install.md`: the usage-log row names `stop_reason`.
- **See it work** (any provider, any system):
  1. Send "hi" and wait for the reply. Open `usage/<YYYY-MM>.jsonl` under the data root. The last `"kind":"request"` line has `"stop_reason":"end_turn"`.
  2. Ask for something that runs a tool. That request's line has `"stop_reason":"tool_use"`.
  3. Restart Gormlin and open Usage detail. The attempt rows still carry `stop_reason` on the wire, because they are rebuilt from the line.
  4. Log: INFO `usage: attempt finalized` with `stop_reason=end_turn` (or `tool_use`, `max_tokens`, `cancelled`, `error`). It is empty for a turn refused before sending.
- **Not compiled here**: none.
- **Still open**:
  - No screen shows the stop reason. The row asked only that it be kept.
  - Lines written before this change have no `stop_reason`.

## bugs--bugs-5#34: valuation decided Ollama cloud from the model name

- **State**: fixed in code on Windows, macOS and Linux. Not yet seen in the real window.
- **Cause**: `internal/usagevaluation/ollama_execution.go:16-24` treated an Ollama attempt as cloud only by route type or a `:cloud` / `-cloud` suffix. `internal/usagevaluation/request.go:106-109` then valued every other attempt on the local daemon routes as local at zero cost, even when the daemon had reported remote coordinates for the model before sending.
- **Change**:
  - `internal/seam/usage.go`: new `ObservedDestination` (`local` | `remote`), and `UsageEffect.ObservedDestination`.
  - `internal/provider/ollama/dispatch_preflight.go`: new `observeDestination`, called at both successful returns of `qualifyDispatch`.
    - `remote` when the `/api/tags` entry or the `/api/show` reply carries remote coordinates.
    - `local` when the inventory lists the model without them, or show names a local weight file.
    - Empty when neither read answered.
    - Nothing on the direct cloud API.
    - It logs INFO `ollama model destination observed` with `destination` and `basis`.
  - `internal/provider/ollama/show_facts.go`: new `dispatchFacts.destination` field.
  - `internal/provider/ollama/adapter.go`: passes it on `BeforeEffect`.
  - `internal/usage/effect.go`: `MarkEffect` stores it on the attempt, and the `usage: provider effect reserved` receipt logs `observed_destination`.
  - `internal/seam/usage_query.go`: `UsageAttemptView.ObservedDestination`.
  - `internal/usagelog/line.go`: `Request.Destination` (`destination,omitempty`).
  - `internal/usage/line.go`: line round-trip.
  - `internal/usagevaluation/ollama_execution.go`: decides in this order and returns the basis:
    1. Direct cloud route.
    2. Observed remote.
    3. Observed local.
    4. Name suffix, only when nothing was observed.
  - `internal/usagevaluation/request.go`: uses it and logs DEBUG `usage valuation: ollama run place decided` (module `usage`) with `observed_destination`, `cloud` and `basis`.
  - `internal/routecost/candidate.go`: this is the follow-through. Auto's cost quote for a pool member now carries the destination from that model's last run in the conversation on the same account and route, so a remote model without the suffix is not quoted as free.
  - `frontend/src/bridge/generated/usage.gen.ts`: regenerated.
  - `docs/manual/accounts.md`: how Usage decides whether an Ollama request was cloud or local.
  - `docs/manual/install.md`: the usage-log row names `destination`.
  - `docs/manual/troubleshooting.md`: the destination log line.
- **See it work** (any system, Ollama app signed in):
  1. In a terminal, make a cloud model with no suffix: `ollama cp gpt-oss:20b-cloud remote-alias`. In Admin › Providers, press Refresh models on "Ollama - cloud via local". `remote-alias` is listed.
  2. Choose `remote-alias` and send "hi". Log: `ollama model destination observed destination=remote basis=api_tags_remote_coordinates`, then `usage: provider effect reserved observed_destination=remote`. The request's line in `usage/<YYYY-MM>.jsonl` has `"destination":"remote"`. Usage detail prices it at Ollama's published rates with the "estimated from Ollama's published rates" wording. Before this change it showed zero, as local inference.
  3. Choose a model held locally on "Ollama - local" and send. Log: `destination=local basis=api_tags_without_remote_coordinates`. Usage shows no cost.
  4. Run with `--debug=usage` and open Usage detail. DEBUG `usage valuation: ollama run place decided` shows `basis=observed_remote` / `observed_local`, and `name_suffix_without_observation` for older lines.
- **Not compiled here**: none.
- **Still open**:
  - Lines written before this change have no destination and are still valued by name, as before.
  - Auto's quote for an Ollama member that has not yet run in the conversation still falls back to the name. The route's model list carries `remote_host` / `remote_model` and could feed that quote, but `routecost` has no access to the model list today.
  - Valuation now prices some relay attempts that it used to show at zero. That is the intended correction, but it moves the plan-credit meter for those accounts.

## Files changed (all paths under C:\Users\jeffr\projects\gormlin)

- Code:
  - internal/provider/ollama/relay_status.go (new)
  - internal/provider/ollama/dispatch_preflight.go
  - internal/provider/ollama/show_facts.go
  - internal/provider/ollama/adapter.go
  - internal/seam/usage.go
  - internal/seam/usage_query.go
  - internal/usagelog/line.go
  - internal/usage/line.go
  - internal/usage/effect.go
  - internal/message/usage.go
  - internal/usagevaluation/ollama_execution.go
  - internal/usagevaluation/request.go
  - internal/routecost/candidate.go
- Generated: frontend/src/bridge/generated/usage.gen.ts
- Manual: docs/manual/accounts.md, docs/manual/troubleshooting.md, docs/manual/install.md
- Not tracked by git: contracts/catalog/ollama-local-cloud-relay.v1.md (git-ignored)

## J04

- **State**: fixed on Windows, macOS and Linux (shared frontend code).

**See it work** (any system): open an agent whose agent_def holds `contextWindow: 131072.0` (for example, make one by typing `131072.0` into **Admin > Agents > Runtime overrides > Context window** on a scratch agent). Edit only its Soul text and press **Save**. It saves (`Saved <name>. Its next turn reads these settings.`), and reopening the agent shows Context window `131072`. Typing `1.31072e5` there and saving shows `131072` after the reload. No `admin.agents.runtime.refused` appears in the log for these saves.
- **Not compiled here**: none (frontend only).
- **Still open**: nothing for this row.

## Row bugs--bugs-5#58: invalid budget error offscreen at form top; field-scoped correction

- **State**: fixed on Windows, macOS and Linux (shared frontend code).
- **Cause**: `StandingAgentsPanel.tsx:105-106` (old) put the `runtimeProblem` string into the section-wide `error`. That error renders as the one `role="alert"` box at the top of the section (`:169`), above three 6-row textareas and the runtime block, so it was offscreen from the Save button. `StandingAgentRuntime.tsx` had no error slot and no `aria-invalid`, nothing moved focus, and the runtime `onChange` (`:204`) left the stale error in place.
- **Change**:
  - `frontend/src/admin/agentRuntime.ts`: `runtimeProblem` returns `{ field, cause, message }` (`RuntimeProblem`, `RuntimeField`) instead of a string.
  - `frontend/src/admin/StandingAgentRuntime.tsx`: new `problem` prop.
    - The refused field gets `aria-invalid="true"` and `aria-describedby="agent-runtime-<field>-error"`, and a `<small role="alert">` under it shows the exact message.
    - A layout effect on each new problem opens the `<details>`, focuses the field (`preventScroll`) and calls `scrollIntoView({ block: 'center' })`. That keeps the field clear of the sticky Admin footer inside `.adminView__body`.
    - The `<details>` is no longer driven by React's `open={active || undefined}`. It opens itself when the agent has overrides, and only the person closes it. Before, emptying the last value while correcting it removed `open` and collapsed the field being typed in.
  - `frontend/src/admin/StandingAgentsPanel.tsx`:
    - The refusal now sets a separate `fieldProblem` state and clears the section-wide error, instead of calling `setError`.
    - `fieldProblem` is cleared by any runtime edit (`editRuntime`), by `choose()` (another agent, a reload, or the reload after a valid Save) and by `newAgent()`.
    - The runtime block is keyed by the loaded agent_def id, so another agent's overrides start open only when that agent has some.
  - `frontend/src/admin/standingAgents.css`: `.standingAgents__fieldError` (error-text colour, sits under its field) and a red border on `input[aria-invalid='true']`.
  - `docs/manual/admin-agents.md`: describes the accepted forms and where the message appears, and when it clears. It also corrects the stated bounds: the manual said Max tokens 1 to 1000000 and Context window 1 to 1000000000, but neither the editor nor the host enforces those for agent overrides. The manual now says "a whole number of 1 or more".
- **See it work** (Windows, macOS, Linux, split and full layouts):
  1. Open **Admin > Agents** and pick an agent.
  2. Scroll down to **Runtime overrides**, type `0` in **Context window**, then collapse **Runtime overrides** with its summary.
  3. Scroll back up so the field is offscreen, scroll down only as far as **Save**, and press it.
  4. **Runtime overrides** reopens. The view scrolls so Context window sits mid-panel, not under the footer. The cursor is in Context window, its border is red, and directly under it is `Context window must be empty (inherit) or a whole number of 1 or more.` Nothing appears in the red box at the top of the section.
  5. Press **Save** again without editing: the field is focused and scrolled into view again.
  6. Press Backspace: the message and red border disappear at once, and the section stays open while the field is empty. Type `131072` and press **Save**: it saves.
  7. Repeat with `3` in **Temperature** and with a tab pasted into **Model**: the message appears under those fields instead.
  8. With a message showing, click another agent in the list, **New agent** or **Reload agents**: the message is gone.
  9. With a screen reader, the message is announced, and focusing the field reads it as the field's description.
  - Logs: the host log shows `cef.event kind=console tag=admin.agents.runtime.refused`, then `tag=admin.agents.runtime.field_focused`, and on the edit `tag=admin.agents.runtime.problem_cleared`. The host log keeps only the tag. The DevTools console for the shell carries the payloads: `{ standing_agent_id, field, cause, effect }`, `{ field, cause, opened }` and `{ field, cause: 'edited' }`. If the field could not be found, a warning `admin.agents.runtime.focus_missed` with `effect: 'message shown at the field without moving focus'` is written.
- **Not compiled here**: none (frontend only).
- **Still open**: not witnessed in the running app (the brief forbids launching). The steps above are the witness to run.

## Row bugs--bugs-6#1: invalid 0 budget feedback shown in view

- **State**: fixed on Windows, macOS and Linux. This is the same change as row #58, which restores the field-scoped behaviour. The message shows in the field's own slot, with role alert and `aria-invalid`, and focus returns to the field, scrolled into view. It clears on edit, on load or reselection, and on the reload that follows a valid Save.
- **Cause**: as row #58. `StandingAgentRuntime.tsx` took only draft/disabled/onChange and so could not show a field error. `runtimeProblem` returned a bare string with no field identity, and `StandingAgentsPanel.tsx` routed it to the top-of-section alert.
- **Change**: same files as row #58.
- **See it work**: steps 1-8 of row #58. The specific witness for this row: `0` in **Context window**, **Save** pressed while scrolled to the bottom of the form, and the exact message in view under the field with the cursor in it.
- **Not compiled here**: none.
- **Still open**: the row notes that the contracts/ folder lost its written description of this behaviour. I did not add a contract, because the brief limits doc changes to `docs/manual/*.md`. The manual now states the behaviour.

## J06

**State**: The code is in for all three systems and covers both ways a page does this:

**See it work** (every system):

Serve the test page `C:\Users\jeffr\AppData\Local\Temp\claude\5f66194b1923410b\16cb5af8-7bb4-4ee2-a3e5-ced799a8d304\scratchpad\tuesday\work\J06-applink-popup.html` over http. On another machine, copy the file, run `python -m http.server 8765` in its folder, and open `http://localhost:8765/J06-applink-popup.html` in a Gormlin tab. It must be http(s): a `file:` page has no usable origin, so nothing is offered for it. The mailto rows need a mail application:
- Windows: a default mail app. Without one, use the Windows Settings row.
- macOS: Mail.
- Linux: whatever `xdg-mime query default x-scheme-handler/mailto` names.

1. **Email us (link, target=_blank)**, **Email us (window.open)** and **Email us (popup window with size)**:
   - No tab appears in the strip and no window opens.
   - The bar above the same page reads "**localhost** wants to open *&lt;mail app&gt;*." with **Open …**, **Always open**, **Never** and **Not now**.
   - **Open …** opens a new message.
2. **Email us (window.open() then location, at once)**: you may see a new tab or window flash. It closes, this tab is showing, and the same prompt is on it.
3. **Email us (window.open('about:blank') then location after 1.5 s)**:
   - Windows and macOS: a blank "New tab" opens and shows for 1.5 s. Then it closes, this tab comes back to the front, and the prompt is on it.
   - Linux: a blank window opens, then closes, and the prompt is on this tab.
   - On every system, **Reopen closed tab** (Ctrl/Cmd+Shift+T) must not bring the blank tab back.
4. **Email us (sized popup window from about:blank, location after 1.5 s)**: a small blank window opens on every system, closes after 1.5 s, and the prompt is on this tab.
5. **Popup that loads example.com, then location after 4 s**:
   - The example.com tab or window must **stay open**.
   - Windows and macOS: example.com's own tab asks "example.com wants to open …".
   - Linux, and popup windows: the opener tab asks, as before this change.
6. **Windows Settings** / **System Settings (target=_blank)**: the same as step 1, with Settings opening after **Open**.
7. **Ordinary web link, target=_blank**: still opens example.com in a new tab. **Same tab** row: the prompt appears and the page stays.

Log lines (INFO receipts, no `--debug` needed):
- **Direct case:**
  - `browser.app_link.page_kept` with `new_window=true` and `decision=new_window_not_created`.
  - Then `browser app link observed` with `new_window=true` and decision `awaiting_operator`, `pending_prompt_updated`, `stored_allow`, `stored_block` or `no_application`.
  - There must be no `cef.event kind=popup_requested` and no `browser popup tab registered` for the click.
- **Blank-popup case:**
  - `browser.app_link.page_kept` with `popup_history=blank` and `decision=navigation_cancelled`.
  - Then `browser app link popup decided` with:
    - `decision=close_popup_tab` (Windows/macOS tab) or `close_popup_window` (Linux, sized popups);
    - `cause=never_committed_own_document`;
    - `opener_handle`, `opener_tab_id`, `popup_handle` (0 for a window), `popup_browser_id` and `anchor_handle` equal to the opener's handle.
  - Then `browser app link observed` on that anchor handle with `popup_history=blank`.
  - Then one of:
    - for a tab: `browser app link popup closed`, with `route=tab`, `opener_shown=true` when the blank tab was showing, and `reopen_record_dropped=true`. The opener switch is logged with visibility cause `app_link_blank_popup`.
    - for a window: `browser app link popup closing` with `route=popup_window`, followed by `cef.event kind=popup_closed`.
- **Row 5:** `browser app link popup decided` with `decision=keep_popup` and `cause=own_document`, and no close line.
- **Failure receipts** (WARN, each with an `effect`):
  - `browser app link popup close failed`: `empty_popup_tab_stays_open` or `empty_popup_window_may_stay_open`.
  - `browser app link opener not shown`: `prompt_waits_on_a_hidden_tab`.
  - A kept blank popup names why: `opener_tab_gone`, `event_tab_not_registered`, `popup_window_not_tracked` or `unreadable`.

## J07

**State**: fixed in code on Windows, macOS and Linux. The change is host Go plus the React panel, with no per-OS code. It compiles, vets and passes the existing package tests on Windows, and `tsc --noEmit` passes. It has not been run in the app (the brief says not to launch it), so no system has been seen working yet.

**See it work** (the same steps on Windows, macOS and Linux):
1. Exported log is listed:
   1. Open a Job run on the Board.
   2. In **TRANSITION LOG EXPORT**, click **Export transition log**. Expect "Transition log exported for revision N."
   3. Open the Jobs tab for that run. Within about 2 seconds, LOGS & TRANSCRIPTS shows a row `transition-log-rN-xxxxxxxx.json`, and the ARTIFACTS count includes it.
   4. Click **Open** on that row. The configured editor opens a JSON file with that name.
2. Survives a restart:
   1. Quit and relaunch Gormlin and select the same run.
   2. The row is still in ARTIFACTS.
   3. TRANSITION LOG EXPORT shows "revision N", its entries, its digest and its recorded path. Before this fix it said "No publication observed".
3. Incomplete list, failure and recovery:
   1. Use a run that left uncommitted changes in a repository.
   2. Rename that repository folder.
   3. Expect ARTIFACTS to show "list incomplete" in the header and "Some files are not listed: their state in your working tree could not be checked." under it.
   4. UNCOMMITTED IN YOUR WORKING TREE and COMMITTED THIS RUN, if empty, say "could not be read completely". Neither says "needs a decision", "NOT COMMITTED YET" or "nothing from this run has been committed".
   5. Rename the folder back. Within about 2 seconds the count and the normal headings return.
4. Logs that prove it:
   - `DAG transition-log export published` (module dag, `receipt_id`).
   - `dag.run.log_export_kept` (debug, module dag, `kept`, `dropped_oldest`).
   - `run artifacts: log export records read` (debug, `records`).
   - `run artifact catalog snapshot built` (`files`, `issue_kinds` such as `review:current_state_unobserved=2`, `file_count_shown=false`).
   - For a whole unread source: `run artifact source unread` (`source`, `decision=list_marked_incomplete`, `effect`), then `run artifact source read again` (`recovered=true`).
   - If keeping the receipt fails: `DAG transition-log export refused` with `phase=record`, `cause=log_export_record` and the effect "the log object was published but not kept with the run…".

## J08

**State**: Fixed on Windows, macOS and Linux. The change is in the host's bridge route, which has no per-system code. Built and checked on Windows only. Not yet seen in a running window.

**See it work** (any system; use a scratch profile, not a real one):
1. In Gormlin, have an agent start a child agent and let it finish. Quit Gormlin.
2. In the scratch data root's `transcripts` folder, move the child's `gen-<hex>.jsonl` to a side folder. Do not delete it.
3. Start Gormlin and open the **Board** tab.
4. Above **Active agents**, the line must read `Child agents: Spawned worker roster could not be read: conversation "<child id>" not found`. Before this fix it ended at "could not be read."
5. Move the file back and restart Gormlin. On the Board's next refresh the line goes away.

Log evidence: no debug flag is needed, because these are warnings.
- `worker roster read failed` with `module=bridge`, `correlation_id`, `error_type=*conversation.NotFoundError`, `cause_type=untyped`, `cause=conversation "<id>" not found` and `effect=no roster page is returned; ...`.
- `bridge: reply error` with the same `correlation_id` and `code=ERR-ROUTE-UNAVAILABLE`.

For a typed failure, the same warning has `code`, `cause_source` and `cause_type=<reason>`, and `cause` holds the operator-safe message. For a corrupt job or record file, it has `cause_type=json_syntax_error`, `json_offset`, and `cause=decode <file>: the retained record is not valid JSON at byte N`.

## J09

**State**: fixed in the host code on all three systems. The defect was in shared Go code (`internal/bridge`) that runs the same on Windows, macOS and Linux. It compiles, and the route was exercised in-process with the exact payload the Board sends. No one has tried it in the real window yet, so it has not been seen working in the app.

**See it work** (same steps on Windows, macOS and Linux):
1. Open **Admin > Usage & limits**. Under **Policy limits**, pick a metered API route and model. Set **Ceiling unit** to `Estimated API cost`, tick **Enabled**, and set a UTC window that includes now. Set **Estimated API cost ceiling** to a tiny amount (for example `0.0001`) in `USD`, then press **Save estimated-money limit**.
2. Send a message (or let a standing agent run) on that route and model until the estimate passes the ceiling. The turn is parked, and the Board shows a ruling card that reads `... estimated API cost · ceiling 0.0001 USD · <window> UTC`.
3. In **New estimated API cost in USD**, enter a higher amount (for example `5`) and press **Raise the ceiling**.
4. The card leaves the Parked state and the held turn is sent. Before this fix, the card showed "Policy park ruling requires an exact action and command identity." and nothing changed. Back in **Admin > Usage & limits**, the same route and model now shows the new ceiling under a new configuration revision.
5. Failure check: raise to an amount that is not above the current one. The button stays disabled, and the host's own check (`policy_ruling_money_not_raised`) still refuses it.

Log messages that prove it happened, in order (some are debug-only; turn on the `bridge`, `conversation`, `policypark` and `config` modules to see them all):
- `bridge: policy park ruling admitted` with `action=raise raise_rules=[estimated_money]` (module `bridge`)
- `conversation.policy_park.ruling_recorded` with `action=raise state=pending` and a `config_command_id`
- `policypark.raise_config_result` with `config_outcome=applied` (Debug, module `policypark`)
- `conversation.policy_park.raise_completed` with `config_outcome=applied ruling_state=ready park_ready=true`
- Refusal path (any malformed raise): `bridge: policy park ruling refused` with `reason=raise_rule_count|raise_on_non_raise_action|action_unknown` and its `effect`

## J10

**State**: Fixed in code on every system. The logic is host-side Go with no per-OS code, so Windows, macOS and Linux all get the same change. It compiles and its targeted test passes on Windows. It has not been seen working in the real app, because the brief says not to launch it. One route is left as it was on purpose: on native-agent models (provider-owned compaction), each request the agent makes still goes to the provider. See Still open.

**See it work** (the same steps on Windows, macOS and Linux):
1. Open a chat on an ordinary (non-native) model route, for example a local Ollama model. Send a few paragraphs of material.
2. Send: "Call introspect with action compact_summarize. After its result arrives, call it again exactly once, then reply DONE."
3. You should see:
   - The first tool row reads "Requested a conversation summary · Summary request recorded for the next provider step".
   - One live card "Summarizing context…" finishes with "done, the history is replaced by a N summary".
   - The second tool row reads "Already summarized with nothing new since; no second summary made".
   - No second compaction card appears.
   - Usage detail, then Context, shows one new checkpoint.
4. Check that summarizing comes back after real work. In a new turn send: "Call compact_summarize, then read any file with fs read, then call compact_summarize again." Both summarize calls should show "Summary request recorded…", and a second compaction card should run after the file read.
5. Check that the operator path is untouched: send `/compact summarize`. It always summarizes. If the agent then calls compact_summarize in the same turn, that row reads "Already summarized…".

Log messages, all with module `message` and `operation_id`:
- `message: summary requested before the next provider request`, with `decision=summarize_before_next_request`. The `cause` is `no_manual_summary_saved_in_operation` or `work_added_since_checkpoint`, and `prior_checkpoint_id` is set.
- `message: conversation context compacted`, with `checkpoint_id` (an existing message).
- `message: summary checkpoint recorded for repeated requests` (debug), with `manual` and `decision=answer_repeats_until_work_added` or `summarize_each_request`.
- `message: summary request answered with the operation's saved checkpoint` (receipt), with `decision=answer_with_saved_checkpoint`, `cause=nothing_added_since_checkpoint`, `checkpoint_id`, `covered_generation`, `covered_working_sequence` and `repeat_requests`.
- `message: work added after the operation's saved summary` (debug), with `cause=tool_result` or `delivered_input` and `tool_call_id`.
- `message: summary request names no active operation` (warning), with `effect=no summary was requested`.

## J16

**State**: fixed in code on Windows, macOS and Linux (shared code). Not yet seen working in the app.

**See it work** (same on Windows, macOS and Linux; start Gormlin with no `--debug`):
1. Have an Ollama account with its cloud relay route enabled. Stop the Ollama daemon:
   - Windows: quit Ollama from the tray.
   - macOS: quit it from the menu bar.
   - Linux: `systemctl stop ollama`, or end `ollama serve`.
2. Open Admin > Usage & limits > Policy limits and press **Refresh models**. The red message at the top names the relay route and its reason.
3. In `logs/gormlin.log.jsonl`, find these WARN lines:
   - `route model discovery failed`: module `modeldiscovery`, `decision=listing_failed`, a `cause` such as `provider_unreachable`, the relay's `route_instance_id`, `observation_id` and an `effect`.
   - `source models route discovery unavailable` (module `providerhost`) with the same `observation_id`.
   - `request_policy.inventory.refresh_partial` with `ui.route_causes` naming `<relay route id>:<cause_type>:<cause_detail>`.
4. Press **Refresh models** again within 15 minutes. No new `route model discovery failed` WARN appears. With `--debug=modeldiscovery` you would see INFO `route model discovery failed again` with `failures_since_warning=1`.
5. Start Ollama again and press **Refresh models**. The relay's line disappears from the message. The log has INFO `route model discovery recovered` with `receipt=true` and `prior_cause` set to the cause from step 3. It is present without any debug module.

## J18

## State

## See it work (same steps on Windows, macOS, Linux)

1. **Stopped, unchanged behaviour.**
   - Send "Write a 1500-word essay on rivers."
   - While it streams, press Escape in the empty composer, or press "Stop current chat".
   - Must appear: the partial essay, and beside the time in the Gormlin heading a grey disc and **Stopped**. There is no "This turn was stopped..." sentence and no extra row.
2. **Interrupted after Gormlin was closed mid-reply.**
   - Send "Use exec to run `sleep 120` (on Windows: `Start-Sleep 120`), then tell me when it finishes."
   - While the exec row is running, end the Gormlin process: Task Manager > End task on Windows, Activity Monitor > Force Quit on macOS, `kill -9 <pid>` on Linux.
   - Start Gormlin and open that conversation.
   - Must appear: the turn's heading shows a warning triangle and **Interrupted**. Hovering the word shows "Gormlin stopped during this turn.". There is no red row with that sentence, and the exec row says no tool result was observed.
3. **Interrupted with saved partial work.**
   - This happens when a provider stream is lost mid-reply after work was produced, for example if the network drops while a long answer streams and the host records the turn as interrupted.
   - Must appear: the partial reply kept, the heading word **Interrupted**, and no paragraph "The provider stopped before its final result was received...". Hover shows that sentence.
4. Reopen the conversation after a restart. The same heading word must appear, with no note and no outcome row.

Log evidence:
- With UI-event debug selected (`--debug=ui.events`), the host logs `transcript.turn_outcome_label` once per turn. It is under module `ui.events`, with `op_id=<operation>` and `ui.outcome=interrupted|cancelled`, `ui.word=Interrupted|Stopped`, `ui.host_note_omitted`, `ui.outcome_rows_omitted` and `ui.cause_on_hover`. It carries no text.
- Host receipts for the same turn:
  - `message: partial committed` with `outcome=interrupted`, for step 3;
  - `conversation.dispatch.interrupted_settled`, or the start-up admission sweep's interrupted result, for step 2.

## J19

**State**: Fixed in code on Windows, macOS and Linux. All three run the same page script, and no file I changed is specific to one system. It compiles on Windows. I ran the generated script in headless Edge (Chromium) against a test form and checked its output (results below). Nobody has seen it in the real Gormlin window yet.

**See it work** (the same on Windows, macOS and Linux, since it is the same page script):
1. Save this page to a file and open it in Gormlin's Browser by typing its `file:///` address into the address field. A copy is at `C:\Users\jeffr\AppData\Local\Temp\claude\5f66194b1923410b\16cb5af8-7bb4-4ee2-a3e5-ced799a8d304\scratchpad\j19\form-check.html`.
   ```html
   <!doctype html><html><head><meta charset="utf-8"><title>Form read check</title></head><body><main>
   <h1>Form read check</h1>
   <p><label>Comment <textarea id="comment">text the page started with</textarea></label></p>
   <p><label>Name <input id="name" type="text"></label></p>
   <p><label>Password <input id="password" type="password"></label></p>
   <p><label>Card number <input id="card" autocomplete="cc-number"></label></p>
   <p><label>Code <input id="code" autocomplete="one-time-code"></label></p>
   <p><label>PIN <input id="pin" style="-webkit-text-security:disc"></label></p>
   <input type="hidden" id="token" value="page-token-123">
   <p><label>Colour <select id="colour"><option>Red</option><option>Green</option><option>Blue</option></select></label></p>
   <p><label><input id="agree" type="checkbox"> Agree</label></p>
   <p><input type="submit" value="Send it"></p>
   </main></body></html>
   ```
2. By hand, do the following:
   - Clear Comment and type `hello from the person`.
   - Type `Pat` in Name, `pw-secret` in Password, `4111111111111111` in Card number, `123456` in Code and `9999` in PIN.
   - Choose Green and tick Agree.
3. In chat, ask the agent: "Read the browser page as text, then as elements, and paste me the result's form_values and each field's value."
4. The following must appear:
   - The text read contains `hello from the person` and `Pat`. It does not contain `text the page started with`.
   - In elements, `#comment` and `#name` have those values, `#colour` has `"value":"Green"` and `#agree` has `"checked":true`.
   - `#password` has `value_withheld: password`, `#card` and `#code` have `autocomplete`, `#pin` has `masked` and `#token` has `hidden`, and none of them has a `value`.
   - Nowhere in either result: `pw-secret`, `4111111111111111`, `123456`, `9999` or `page-token-123`.
5. For the original case, ask the agent to type into the Comment box with type_into_selector and then read the page as text. The typed text must appear in the read.
6. **Log proof**: module `browser`, message `browser page read observed`, with `format`, `form_values_read`, `form_values_withheld` and `form_values_withheld_reasons`. On the elements read for the page above, `form_values_withheld` is 5 and the reasons include `password`, `autocomplete`, `masked` and `hidden`. The log never contains the values.

## J20

## State

## See it work

The steps are the same on Windows, macOS and Linux.

1. **A known note reads as plain words and the row stays choosable.**
   - Set up an Ollama "cloud via local" account, and turn cloud features off in the Ollama app.
   - Open a chat, click the model chip, and look at the relay rows.
   - Each row ends in "Ollama cloud features are off on the local server · enable them in Ollama". No `ollama:` text appears, and clicking the row selects it.
2. **The saved-choice row and the chip tooltip.**
   - Choose an Ollama local model in a chat.
   - Outside Gormlin, make that name point at an embedding model: `ollama cp nomic-embed-text <that name>`.
   - In Admin › Providers, click **Refresh models** on the route, then go back to the chat.
   - Hover the model chip. The tooltip must read "not in current model list: The route lists this model as unable to chat (Chat not advertised). Choose a chat model." It must not contain `ollama: chat_completion_unsupported`.
   - Open the menu. The saved row shows the same sentence.
3. **The relay account codes.**
   - These reach a model row only when the Ollama app's account changes or signs out between the listing's two reads, so a tester cannot produce them on purpose.
   - When they occur, the rows read "Ollama app signed into another account · see Admin › Providers" or "Ollama sign-in not confirmed · sign in to the Ollama app".
   - Admin › Providers shows the same text beside each model, and hovering it shows the code.
4. **An unmapped code.** No current host path produces a code without wording, so this cannot be shown in a real window today; the regression test covers it. If one appears:
   - The row reads "Model note · see Admin › Providers", and Admin shows the code beside the model.
   - With `--debug=ui.events`, the log shows `composer.model_picker_notes` with `decision=row_shows_admin_pointer` and the code in `unmapped_note_codes`.

Log names: `composer.model_picker_notes` (new) and `composer.model_picker_route`. Both are `ui.events` debug records, logged as the event name under module `ui.events`.

## J21

**State**: Fixed in source on Windows, macOS and Linux. The change is frontend only, and the same React code runs in all three. `npx tsc --noEmit` in `frontend` exits 0. Nobody has seen it work in a real window yet; the brief does not allow launching the app. I also fixed the Admin holds panel (NEEDS YOUR RULING), which sits in the same Runs section and had the same fault.

**See it work** (identical on Windows, macOS and Linux):
1. Start Gormlin with `--debug=ui.events`, or tick `ui.events` under Admin > Diagnostics > Choose modules and click Save changes.
2. Open the **Admin** tab, then **Runs & worker controls**. **NEEDS YOUR RULING** and **Job runs** are both closed.
3. Click **Job runs**. It opens and the run list loads. Type something in its **Search** box and pick a run.
4. Click the **Chat** tab (or Jobs or Board), then **Admin** again. **Job runs** is still open, with the same search text, the same selected run and the run list showing. You don't need to click anything.
5. Click **General** in the Admin rail, then **Runs & worker controls**. **Job runs** is still open.
6. Close **Job runs**, switch to Chat and back. It stays closed.
7. Repeat steps 3 to 6 with **NEEDS YOUR RULING**. It behaves the same way.
8. On the **Board**, the ruling inbox still starts open, and collapsing it still works.

Log lines (module `ui.events`, written by the bridge from the page's ui events):
- `jobs.disclosure.changed` with `ui.disclosure=job_runs` (or `holds`), `ui.open=true|false`, `ui.holder=shell`, `ui.cause=operator`. Written when you click a summary.
- `jobs.disclosure.mounted` with `ui.disclosure=job_runs` (or `holds`), `ui.open=<the state you left>`, `ui.holder=shell`. Written each time the Runs section mounts, which proves a return restored the held state. On the Board the same lines carry `ui.disclosure=ruling_inbox` and `ui.holder=panel`.

## J22

## State

## See it work (same steps on Windows, macOS, Linux)

1. Get a model row captioned "Unverified model ID". The menu shows these rows when its list was read for a different route or credential generation than the route has now (`useComposerModelOptions.ts:121-132`, `composerModelInventory.ts:23-33`). For example, with a local Ollama account:
   - quit Ollama;
   - in Admin → Providers, sign the account in again or save a change to its route;
   - go back to Chat and open the model menu: the listed rows now read "Unverified model ID";
   - start Ollama again.
2. In a conversation, pick one of those rows and send a short message. Wait for the reply.
3. Look at the context meter under the composer. It must show a count and percentage, like `ctx 12.3k/180.0k · 6.8%`, with no "estimated" and no `~`. Hover it: it gives "Context: N of M usable tokens for this model". Open **Usage detail**, then **Context**. It must say "Last observed request: N input tokens; Gormlin default window …" (or the documented or configured window), plus "Window … the model was chosen without a current model list confirming it — Refresh models and choose it again to read its real limit". It must **not** say "used a different model or account" or "No provider has counted this conversation yet".
4. Refresh models, then pick the same model again from a normal row (no "Unverified model ID"). The meter keeps that request's count. The window now comes from the provider's model list: "Input usage is from the last request; the model limit is from the last successful inventory observation …".
5. Pick a different model and do not send. The meter shows an estimate. Usage detail says "Estimated from the last observed request, which used a different model or account". That is now the only case where this wording appears.

Logs that show it happened:
- `usage query reply` (module `bridge`, Info; select `bridge` under Admin → Diagnostics). After step 3 it must show:
  - `context_target_explicit_unverified=true`
  - `context_status=observed`
  - `context_reason=last_provider_request` or `last_provider_request_historical`
  - `context_window_source_reason=selected_route_model_unverified`
  - `context_model_id` set to the picked model

  Before the fix this showed `context_reason=selected_route_model_mismatch` and `context_measurement_source=next_request_estimate`.
- `message.context_preparation_decision` (module `message`, receipt) on the next send with that pick must show `status=observed`, `measurement_source=route_inventory` and `reason=observed_input_below_threshold` (or `_exceeds_`). Before, it showed `local_estimate` with `measurement_reason=selected_route_model_mismatch`.
