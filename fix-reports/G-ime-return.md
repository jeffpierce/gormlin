# G: IME Return in the app's own text fields

Row `baseline--text-input#14`: in the app's own text fields, a Return that accepts an input-method candidate must not send or submit anything.

## State

- **macOS (BROKEN):** fixed in the frontend code. Type-checked only. The app was not launched (brief rule 9), so nobody has seen it work yet. It needs the macOS check below.
- **Windows, Linux (WORKS_IN_CODE):** they run the same frontend code. On those systems the key arrives as `Process` with keyCode 229, so the new check returns early in exactly the cases where no handler matched before. No change in behaviour is expected there.

## Cause

Every Return handler in the app tested only `event.key === 'Enter'`, with no composition test. Examples: `frontend/src/shell/Composer.tsx:152-155` (old lines), `useSlashMenu.ts:59`, `QuickActions.tsx:40`, `BrowserJSDialog.tsx:86`, `BrowserFindBar.tsx:31`, `BrowserChrome.tsx:209`, `MemoryRecall.tsx:106`, `MemoryBankAdminPanel.tsx:28,47`, `DAGHolds.tsx:236`.

On macOS, Chromium gives the input method's Return to the page as key `'Enter'` with `isComposing` true and keyCode 229. That is the second reader's finding about Chromium; I did not witness it in Gormlin. Gormlin's own macOS key code does not change the human key path, which I checked by reading it:
- `internal/browser/cef/shim_content_key_darwin.m:41-51` overrides `interpretKeyEvents:` only for the agent's synthetic event.
- `shim_mac_key_route_darwin.m:90-99` consumes only Cmd-Q.

The same unguarded pattern covered Escape. On macOS, the Escape that cancels a composition also closed the open dialog or panel, cancelled a rename, or stopped a driving agent (`useKeyboardMap.ts:76-104`).

## Change

New file: `frontend/src/primitives/keyboard/inputMethodKey.ts`. Its function `inputMethodOwnsKey(event, field, surface)` returns true when `isComposing` is set or keyCode is 229.

When the key is one a field acts on (Enter, Escape, Tab, arrows, Page Up/Down, Home, End), it also logs. To keep the log quiet, the same field and key held again with no other key between them log only once.

Each handler calls it first and returns:
- `frontend/src/shell/Composer.tsx`: the chat box, which also covers the slash menu (Composer is the only caller of `useSlashMenu`, which is unchanged) and the Escape take-back. The first-key probe `composer.key.received` now runs before any handler, so a first key that the input method or the slash menu takes is still recorded.
- `frontend/src/shell/QuickActions.tsx`: the filter box.
- `frontend/src/browser/BrowserJSDialog.tsx`: a page's prompt dialog (Enter, Esc, Tab).
- `frontend/src/browser/BrowserFindBar.tsx`: Find in page.
- `frontend/src/browser/BrowserChrome.tsx` (`onChatbarKeyDown`): the address bar. Another agent edited this file at the same time; my two lines are intact and the file is 298 lines.
- `frontend/src/admin/MemoryRecall.tsx`: the Recall box.
- `frontend/src/admin/MemoryBankAdminPanel.tsx`: the Similarity and Find boxes.
- `frontend/src/dag/DAGHolds.tsx`: Ctrl+Enter in the hold reply box.

Escape owners that close something holding a text field, guarded the same way:
- `frontend/src/primitives/modal/Modal.tsx` (Quick Actions, review feedback/reject, ask-user dialog)
- `frontend/src/shell/useKeyboardMap.ts` (app Escape: close, or stop the driving agent)
- `frontend/src/shell/ConversationWorkflowControls.tsx` (picker search, rename, Escape)
- `frontend/src/shell/ComposerChips.tsx` (model search: Down, Esc)
- `frontend/src/goals/GoalsPanel.tsx`
- `frontend/src/control-plane/WorkerRoster.tsx` (title rename)
- `frontend/src/browser/BrowserBookmarks.tsx` and `frontend/src/browser/useBrowserPanels.ts` (the Bookmarks filter)
- `frontend/src/help/HelpView.tsx` (Help search)

Manual:
- `docs/manual/keyboard.md` has a new section, "Typing through an input method".
- `docs/manual/chat.md` has one paragraph under the composer key table.

Checks: in `frontend`, `npx tsc --noEmit` exits 0, run again after the other agent's `BrowserChrome.tsx` edit. No Go files changed and no wire types changed. All touched files are at or below 300 lines.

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

## Not compiled here

Nothing. The change is frontend only and shared by every system. No platform-specific file was touched.

## Still open

- **Not witnessed on any system** (the brief forbids launching the app). The macOS run above is the proof still owed.
- **Forms were not changed** (conversation rename, worker title, Help search, Goals editor, admin forms). Chromium submits a form on its own only on a keypress carrying Return, and a Return the input method takes produces no keypress. That is Chromium's behaviour and is not witnessed here; step 9 checks it.
- **Korean on macOS:** some Korean input methods accept the syllable and pass Return on in the same press, which gives a second keydown that is not composing. That second Return would send, as it does in Chrome. Not checked.
- **Unchanged Escape handlers:** the ones with no text field inside them (tab and overflow menus, the chat tab strip menu, Tooltip) were left as they were.
