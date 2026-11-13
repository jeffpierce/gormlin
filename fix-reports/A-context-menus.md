# Unit A: page context menus and View page source

Branch `browser-input-fixes`, working tree only (nothing staged or committed). The app was not launched; no row
has been seen working in a real window yet.

## The shared cause (rows 4, 5, 6 and the menu half of 31)

Page tabs are Chrome style on all three systems (Windows `shim_contexts.c:92`, macOS
`shim_mac_page_create_darwin.m:15-18`, Linux leaves the default, which CEF resolves to Chrome style for windowed
browsers). A Chrome-style menu carries Chrome's own command ids (`IDC_BACK` 33000, `IDC_CONTENT_CONTEXT_COPY` 50150,
`IDC_VIEW_SOURCE` 35002, ...). The page filter, `cef_content_command` in
`internal/browser/cef/shim_context_menu_filter.c` (old lines 32-40), accepted only CEF's Alloy `MENU_ID_*` ids
(100-206), so `remove_disallowed` stripped every Chrome item and the page menu was just "Gormlin Home" (the repo's
own receipt: offered `[33000,33001,33002,35004,35003,35011,51034,35002,50162]`, kept `[26504]`).

The fix is one Chrome-id allow list, `chrome_page_command`, used for page kinds only; the `MENU_ID_*` path for the
Alloy shell is unchanged. Items Chrome would open in the page's hidden Chrome window (open link/image in new
tab/window, search the web) stay removed; Gormlin opens those itself.

---

## Row baseline--pointer#4: right-click on an empty part of a page (Back, Forward, Reload, Stop)

- **State**: fixed in code on Windows, macOS and Linux; compiled on Windows only. Not seen in a window.
- **Cause**: `shim_context_menu_filter.c` kept only `MENU_ID_BACK/FORWARD/RELOAD/STOPLOAD` (100-104); a Chrome-style
  page offers `IDC_BACK/FORWARD/RELOAD/STOP` (33000/33001/33002/33006), so all were removed.
- **Change**: `internal/browser/cef/shim_context_menu_filter.c` (includes `include/cef_command_ids.h`; new
  `chrome_page_command`, called from `cef_content_command` for page kinds).
- **See it work** (each system): open any web page (for example https://example.com), follow one link so Back is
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
