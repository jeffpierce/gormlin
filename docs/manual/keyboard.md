# Keyboard shortcuts

This page lists the keys Gormlin responds to. Everything here is wired in the app today.

## Which modifier key

Use **Ctrl** on Windows and Linux and **Cmd** on macOS. Where this page says "Ctrl/Cmd", that is what it means. The app's own handlers accept either key on any system, but the Browser's shortcuts want the platform's own key (Ctrl on Windows and Linux, Cmd on macOS), whether the focus is in its toolbar or in the page.

The Quick Actions list prints its hints with "Ctrl" (for example "Ctrl+7") on every system. On a Mac, read that as Cmd.

## Typing through an input method

When you type Japanese, Chinese, Korean or another language through an input method, the text it is still composing (usually shown underlined) is its own, and so are the keys it uses on that text. In every text box of the app, on every system:

- The Enter that accepts the candidate does only that. It does not send the chat message, run a slash command or a Quick Action, answer a page's dialog, step through Find, open an address-bar suggestion, run a Memory Bank search or release a hold.
- The Escape that cancels the composition does only that. It does not close the dialog, menu, panel or picker the box is in, cancel a rename, take back a held message or stop an agent.
- Tab and the arrow keys used to choose a candidate do not move a list's highlight or the focus.

Once the text is accepted, the keys do what the rest of this page says.

## Moving around the app

These work anywhere in the main window, except while a dialog is open (a dialog keeps its own keys, see [Dialogs and menus](#dialogs-and-menus)) and while first-run setup is showing. While keyboard focus is in the Browser (its toolbar, a panel or the page), or on no control at all while the Browser is showing, Ctrl/Cmd+1 to 9 pick a browser tab instead (see [The Browser](#the-browser)), so Ctrl/Cmd+1, 2, 6, 7 and 8 do not do what this table says there. Press F6 from the Browser toolbar, or click the chat, to leave the Browser first.

| Keys | What it does |
| --- | --- |
| Ctrl/Cmd+1 | Move focus to the chat (opens the chat first if it is hidden in a narrow window). |
| Ctrl/Cmd+2 | Move focus to the stage (the tabbed area beside the chat). |
| Ctrl/Cmd+6 | Open the Browser and put the cursor in its address bar. |
| Ctrl/Cmd+7 | Open Jobs. |
| Ctrl/Cmd+8 | Open the usage detail. |
| Ctrl/Cmd+\ | Collapse the chat. |
| Ctrl/Cmd+K | Open the conversation picker with its "Search conversation titles" box focused. |
| Ctrl/Cmd+Shift+P | Open Quick Actions. |
| F1 | Open Help, the manual, in the stage. |
| F6 / Shift+F6 | Move focus to the next / previous zone (see below). |

Ctrl/Cmd+5 is reserved for Teams. Teams is not available in this build, so the key does nothing.

### Focus zones

The window has three zones: the top bar, the chat, and the stage. F6 moves forward through them in that order and wraps around; Shift+F6 moves backward. Gormlin remembers where you were in each zone and puts you back there. A short spoken-style announcement ("Focus zone changed") is sent to screen readers.

Tab and Shift+Tab stay inside the current zone and wrap from the last control to the first. Use F6 to leave a zone.

On a fresh start, the first Tab you press (before you click anything) lands on a row of skip links that appear on screen: "Skip to top bar", "Skip to chat", "Skip to stage" and "Skip to stage tab bar". Press Enter on one to jump there. Pressing any other key, or clicking, dismisses that first-Tab behaviour.

### Zoom

Ctrl/Cmd and `+` (or `=`), `-`, or `0` zoom the whole app in, out, or back to the default. Gormlin tells you the new level ("App zoom is 110%") and remembers it for the next start.

If keyboard focus is inside the Browser (its toolbar or panels, or the page itself), the same keys zoom the web page instead of the app.

### Quick Actions

Ctrl/Cmd+Shift+P opens a small command list called Quick Actions. Type to narrow the list, Up and Down move through it, Enter runs the highlighted action and closes the list, and Esc closes it without running anything. The list contains Open Board, Open Jobs, Open Browser, Open Admin, Open Help, New conversation, Search conversations, Open usage detail, and, only while an agent is driving the browser, "Stop the agent driving the browser".

### Esc

Esc is handled in this order, and one press does only the first thing that applies:

1. It closes an open dialog, menu or suggestion list.
2. Otherwise, if an agent is driving the browser, it stops the agent.
3. Otherwise it does nothing at the app level.

In the chat box, Esc has its own meaning (next section).

## The chat box

| Keys | What it does |
| --- | --- |
| Enter | Send the message. If the agent is already working, the message is queued behind the current work. |
| Shift+Enter | Start a new line (inside a list item, a line break within the item). |
| Enter in a list | Next bullet or number; Enter on an empty item ends the list. Ctrl/Cmd+Enter sends from inside a list. |
| Enter in a code block | New line in the block; Enter three times at the end (or the Down arrow) leaves it; Ctrl/Cmd+Enter sends. |
| Enter in a quote or heading | Quote: a new line, and Enter on an empty line leaves the quote. Heading: the next paragraph. Ctrl/Cmd+Enter sends. |
| Enter on the phone view (touch screen) | New line; the Send button sends. Ctrl/Cmd+Enter from a hardware keyboard still sends. |
| Tab / Shift+Tab in a list | Indent / outdent the item. Tab on a first item, and outside a list, moves focus on, so the box never traps the keyboard. |
| Ctrl/Cmd+Enter | Send now and interrupt the agent's current work. The hint under the box says: "Enter queues; Ctrl or Cmd+Enter sends now and interrupts." |
| Esc | If your last message is still in its brief hold before sending, cancel it and put the text and attachments back in the box ("Send cancelled. Message and attachments restored."). If the box has text or an attachment in it, nothing else happens. If the box is empty, Esc asks Gormlin to stop the current chat run. |
| Ctrl/Cmd+B | Run in background: while the agent is waiting on a command it ran, move that command to the background so the agent carries on (see [Chat](chat.md#stopping-a-reply)). It works with the keyboard anywhere in the chat, or in a Board pane's conversation for that conversation. With nothing waiting it does nothing. |

Enter does nothing when the box is empty (and has no ready image), or when sending is not currently possible (for example no model is chosen).

### The slash menu

Type `/` as the first character of the box, with no space after it, and a list of chat commands opens above it. It narrows as you type. At first it shows the common matches plus an "All commands" row.

| Keys | What it does |
| --- | --- |
| Up / Down | Move the highlight (wraps around). |
| Enter | Run the highlighted command if it is one that runs at once, otherwise put it in the box. On the "All commands" row it shows every command. If you have already typed the command in full, Enter simply sends it. |
| Tab | Put the highlighted command in the box without running it. A command that takes a message gets a trailing space so you can keep typing. |
| Esc | Close the list. It stays closed until you change the text. |

The commands themselves are listed in [Chat](chat.md).

## Reading the conversation

Click into the transcript (or Tab to a message) and:

| Keys | What it does |
| --- | --- |
| Up / Down | Move to the previous / next message. |
| Home / End | Jump to the first / last message. |
| PageUp / PageDown | Scroll. |

Arrow keys keep their normal job inside text fields and code blocks. Scrolling up with the keyboard turns off following the latest output; see [Chat](chat.md).

## Tab strips

The conversation tabs, the stage tabs (Board, Jobs, Browser, Admin and so on) and the Browser's own tabs are standard tab strips. Tab reaches the strip once; arrows move inside it.

| Keys | What it does |
| --- | --- |
| Left / Right | Previous / next tab. |
| Home / End | First / last tab. |
| Enter | Open the focused tab. |
| Delete | Close the focused tab, if it can be closed. |
| Menu key, or Shift+F10 | Open the tab's actions menu (conversation tabs). |
| Ctrl+Shift+Left / Right (or PageUp / PageDown) | Move the focused tab, in strips that allow reordering. |

Inside an open tab menu or the overflow menu, Up, Down, Home and End move between items, and Esc closes it.

## The Browser

Browser keys follow Chrome. They work in two situations:

- Focus is in the Browser toolbar or one of its panels (handled by the app).
- Focus is in the web page itself (handled by the Gormlin host).

These keys always work, even while an agent is browsing: like your toolbar clicks, they act at once, and the agent's next browser action is not done; it is told you used the browser and re-reads the page. See [Browser](browser.md) for control handoff.

| Keys | What it does |
| --- | --- |
| Ctrl/Cmd+L | Focus the address bar and select its contents. |
| Ctrl/Cmd+T | New tab. |
| Ctrl/Cmd+Shift+T | Reopen the last closed tab. |
| Ctrl/Cmd+Shift+N | New secure tab. |
| Ctrl/Cmd+W | Close the tab (or the open answer, if an answer is selected). |
| Ctrl/Cmd+Tab / Ctrl/Cmd+Shift+Tab | Next / previous tab (wraps around). |
| Ctrl/Cmd+PageDown / PageUp | Next / previous tab. |
| Ctrl/Cmd+Shift+PageDown / PageUp | Move the current tab right / left (page focus). |
| Ctrl/Cmd+1 to 8 | Go to that tab by position. Ignored if there is no such tab. With Browser focus these take the place of the app's Ctrl/Cmd+1, 2, 6, 7 and 8. |
| Ctrl/Cmd+9 | Go to the last tab. |
| Ctrl/Cmd+R, or F5 | Reload. |
| Ctrl/Cmd+Shift+R, or Shift+F5, or Ctrl+F5 | Reload, ignoring the cache. |
| Alt+Left / Alt+Right | Back / forward. |
| Esc | Stop loading, while a page is loading. On a page that has finished loading, Esc goes to the page. In the address bar, Esc closes the suggestion list, and a second Esc restores the page's address and leaves the field. |
| Ctrl/Cmd+F | Open find in page. Enter finds the next match, Shift+Enter the previous, Esc closes the find bar. |
| Ctrl/Cmd+D | Bookmark the current page. On a page that is already bookmarked the bookmark stays; remove it with the filled star or from Bookmarks. Does nothing on a blank tab. |
| Ctrl/Cmd+Shift+O | Open Bookmarks. |
| Ctrl/Cmd+H | Show History. |
| Ctrl/Cmd+J | Open Downloads. |
| Ctrl+U (Cmd+Option+U on a Mac) | View page source: open the page's source in a new tab. With focus in the page, a page that uses the key itself (an editor's underline, say) keeps it. A secure tab's source opens in a secure tab. |
| Ctrl/Cmd+`+`, `-`, `0` | Zoom the page in, out, reset. |

In the address bar, Tab cycles the bar's intent (the small button at its left names the current one); Shift+Tab leaves the field. Up and Down move through suggestions and Enter picks the highlighted one.

### Where typing goes

- Clicking into the app's own controls (the chat box, the address bar, a panel) takes the keyboard from the web page on every system: what you type goes to what you clicked. On Linux this holds while the pointer rests over the page too.
- Coming back to the window (Alt+Tab, or closing a popup window or a file chooser) puts the keyboard back where it was: in the web page if you were typing there, otherwise in the app. If that tab was closed or hidden in the meantime, or an agent is driving the Browser, the keyboard goes to the app. If you come back by clicking, it goes where you clicked. On a Mac, Cmd+Tab back does the same.

### Per-system differences in the Browser

- Windows and Linux: Alt+Left, Alt+Right, F5 and Esc-to-stop work while the page has focus.
- macOS: Alt+Left, Alt+Right, F5 and Esc-to-stop are not handled while the page has focus; they work with focus in the Browser toolbar. Cmd takes the place of Ctrl for every other chord, and View page source is Cmd+Option+U. Cmd+Tab is taken by macOS to switch applications, so use Cmd+PageDown or PageUp to change tabs.
- Every system: with the page focused, F6 and Shift+F6 hand focus back to the Gormlin window and move to the next or previous zone.
- macOS: with the page focused, Esc moves focus to the Browser's address bar. On Windows and Linux, Esc on a loaded page belongs to the page.

## Admin

- The Admin section list on the left is a vertical tab list. Tab reaches it once; Up and Down move between sections, Home and End jump to the first and last, and Enter or Space opens the focused one.
- The "Search settings" box above the list narrows the list to sections that match. When you open a section while text is in the box, Gormlin scrolls to the first heading or label that matches what you typed and highlights it. If nothing matches within about three seconds, a message says so. See [Admin](admin.md).
- In the Memory Bank, Enter in the Find, Recall or Similarity box runs that search. Nodes in the memory graph can be opened with Enter or Space. See [Memory](memory.md).

## Dialogs and menus

- A modal dialog traps focus: Tab and Shift+Tab cycle among its controls, and Esc closes it. The app-level shortcuts above do not fire while a dialog is open.
- The conversation picker closes with Esc. While you are renaming a conversation in it, the first Esc cancels the rename.
- Down arrow in the picker's search box moves into the list of conversations.
- The Browser's menu button closes with Esc.

## Native menu (macOS)

On a Mac, Gormlin installs a standard menu bar with these key equivalents: Hide Gormlin (Cmd+H), Hide Others (Cmd+Option+H), Quit Gormlin (Cmd+Q), Close Window (Cmd+W), Undo (Cmd+Z), Redo (Cmd+Shift+Z), Cut, Copy, Paste and Select All (Cmd+X, C, V, A), Minimize (Cmd+M), and Gormlin Help (Cmd+?). Windows and Linux have no menu bar; the keys above are the full set.
