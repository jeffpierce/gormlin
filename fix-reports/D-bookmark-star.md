# D: bookmark star (baseline--navigation#38)

Row: starring a page that is already bookmarked when the bookmark is older than the newest 100.

## State

Fixed in shared code (Go host and React chrome) on Windows, macOS and Linux. It compiles on Windows and the library tests pass. Nobody has tried it in the real window yet. No file that compiles only on one system was changed. macOS Cmd+D reaches the same Go path: `shim_mac_command_darwin.m` maps `IDC_BOOKMARK_THIS_TAB` to key D, then `chromeKeyAction` gives `bookmark_page`, then `addBookmark`.

## Cause

There were two causes.

1. **The star read the wrong list.** It was lit from the loaded list, which holds only the newest 100 bookmarks (`frontend/src/browser/BrowserChrome.tsx:57`, `state.bookmarks.some(url)`). The star action and Ctrl/Cmd+D were a toggle against the whole store (`internal/browser/library/bookmarks.go:126-149`, `ToggleBookmark`). So on an older bookmark the star showed "Bookmark current page", and pressing it or Ctrl/Cmd+D deleted the bookmark.
2. **The store lookup missed any address with `&`.** I found this while reading and confirmed it by running it. `findBookmark` searched the Palace for the raw address (`bookmarks.go:66`). Records are stored as JSON from `encoding/json`, which writes `&` as `&`, so an address with `&` (search results, video links) was never found. A run before the fix showed it: toggling `https://video.example/watch?v=abc&t=10` twice gave two bookmarks. The star now depends on this lookup, so it had to be fixed. `RemoveHistoryURL` had the same miss (`history_remove.go:32`), so removing such an address from History left it in the store.

## Change

- **Store** (`internal/browser/library/bookmarks.go`):
  - `ToggleBookmark` is replaced by `AddBookmark`. It adds the page, or keeps the bookmark if one exists. It never removes one.
  - New `IsBookmarked` searches the whole store.
  - `AddBookmark` and `RemoveBookmark` hold the new `Store.marks` lock (`store.go`), so a held-down Ctrl+D cannot save one address twice.
- **Lookup** (`internal/browser/library/palace_link.go`): new `addressNeedle` searches for the quoted JSON form of the address. That form matches the stored record exactly. `findBookmark` and `RemoveHistoryURL` (`history_remove.go`) both use it.
- **Wire** (`internal/seam/browser_library.go`): `BrowserTab` gets `bookmarked`. It is not saved with the layout.
- **Action rename**: `toggle_bookmark` is now `bookmark_add`, which adds or keeps and never removes. Changed in `internal/seam/wire_browser_actions.go` and `internal/bridge/route_browsercontrol.go`. I regenerated `frontend/src/bridge/generated/browser.gen.ts` with `go run ./tools/wiregen -surface browser`. The diff is only the action name and `bookmarked?`, and `wiregen -check` passes.
- **Host** (new `cmd/gormlin/browserbookmark.go`): each tab keeps its star state.
  - The store is read on every address commit (`browserstate.go`, EventAddress) and from `postState` for the active tab when its address has not been read yet (restored tabs, failed-load addresses).
  - At most one read runs per tab, and none for a secure tab. A result is applied only if the tab still shows that address and no add or remove changed the star since. A failed read leaves the star unlit for that address, with no retry loop.
  - `addBookmark` replaces `toggleBookmark`, which is removed from `browsertabs.go`.
  - `browsertabstate.go` publishes the flag.
  - `browsercontrol.go` and `browserkeyboard_chrome.go` call `addBookmark`.
  - In `browserlibrary_edit.go`, a removal clears the star on every tab showing that address. A refused removal makes the host read the store again.
- **Frontend**:
  - `BrowserChrome.tsx`: the star is lit from the active tab's `bookmarked`. Clicking the empty star sends `bookmark_add`. Clicking the filled star sends `bookmark_remove` with the address shown.
  - `useBrowserShortcuts.ts`: Ctrl/Cmd+D with focus in the browser controls sends `bookmark_add`.
- **Manual**: `docs/manual/browser.md` (Bookmarks) and `docs/manual/keyboard.md` (Ctrl/Cmd+D).
- **Tests**:
  - New `internal/browser/library/bookmark_lookup_test.go` covers the demonstrated failure: a bookmark older than the newest 100, with `&` in the address, reads as bookmarked, is kept when added again, and is gone after a removal by name.
  - `palace_store_test.go` and `remove_test.go` are updated to `AddBookmark`. The second-press expectation changed from "removed" to "kept".

Checks: build of `./cmd/gormlin ./internal/bridge ./internal/seam ./internal/browser/library` exits 0. The first try failed to link on `shim_context_menu_search_label` in another agent's unfinished context-menu edit; the retry passed. `go vet` on those packages and `gofmt -l` both print nothing. `npx tsc --noEmit` exits 0. `go test` on `./internal/browser/library` and `./internal/bridge` passes.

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

## Not compiled here

None. Every changed file compiles on Windows.

## Still open

- **The Bookmarks list is still capped.** It shows only the newest 100, and the startup warning `bookmarks_or_history_beyond_the_limit_not_loaded` still applies. An older bookmark is now starred correctly and kept, but it does not appear in the list or in address-bar suggestions. That is the separate truncation behaviour, not this row.
- **The star needs one store read after each address commit.** It reaches the window in the next state post, typically within milliseconds. Until then the star is empty, and a click in that window adds or keeps, so it cannot delete.
- **History change outside this row.** The `RemoveHistoryURL` change (same `addressNeedle`) fixes removing a visited address with `&` from History. It is outside this row; whoever owns History should confirm it in the window: remove such an entry and check that it does not come back after a restart.
