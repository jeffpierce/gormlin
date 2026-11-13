# The Browser

Gormlin has a real web browser built in (Chromium, through CEF). It lives on the **Browser** stage tab, next to your chats. You use it like any browser, and your agents can use it too, with you able to take the wheel at any moment.

This page covers the tab strip, the address field, find, zoom, history, bookmarks, downloads, page prompts, secure tabs and single sign-on, agent control, Mac window sharing, and site tools (WebMCP).

## Getting to the Browser

The **Stage** tab bar holds the surfaces that sit beside Chat.

<!-- recheck: header-ui -->
In the wide layout the tabs run Board, Browser, Jobs, Admin. When the window is too narrow for a split, Chat joins the bar as the first tab and the order becomes Chat, Board, Jobs, Browser, Admin. Click **Browser** to open it. Teams is not part of this release and does not appear.

The Browser keeps running while you look at another tab: pages keep loading, and an agent that is browsing keeps going.

## Tabs

The tab strip sits at the top of the Browser, labelled "Browser tabs". Each tab shows the page's icon (a spinner while it loads, a placeholder when the page has none) and its title ("New tab" until the page has one).

<!-- recheck: header-ui -->
### Open, switch, close

- **Open new tab** (the plus button at the end of the strip, or Ctrl+T) opens a blank tab on Gormlin Home.
- **New secure tab** (the lock-with-plus button beside it, or Ctrl+Shift+N) opens a [secure tab](#secure-tabs).
- Click a tab to switch to it. Ctrl+Tab and Ctrl+PageDown go to the next tab, Ctrl+Shift+Tab and Ctrl+PageUp to the previous one, Ctrl+1 to Ctrl+8 jump to that tab, and Ctrl+9 jumps to the last.
- Click the close mark on a tab, or press Ctrl+W, to close it. A page with unsaved work asks first ("Leave this page?", see [JavaScript and page dialogs](#javascript-and-page-dialogs)).
- You cannot close the last tab: if the final tab goes away, Gormlin opens a fresh Home tab so the Browser is never empty.

On a Mac the same chords use Command instead of Ctrl. The [keyboard page](keyboard.md) has the full list.

### Reorder and pin

- Drag a tab left or right to reorder it, or press Ctrl+Shift+PageUp / Ctrl+Shift+PageDown to move the current tab one place.
- Right-click a tab for **Tab actions**: **Pin tab** (or **Unpin tab**), **New tab**, **New secure tab**, **Close tab**, **Close other tabs**.
- A pinned tab shrinks to its icon, stays at the front of the strip, and has no close mark. Unpin it before you close it. **Close other tabs** leaves pinned tabs open.

### Restore

- **Reopen closed tab** (Ctrl+Shift+T, or in the Browser menu) brings back the most recently closed tab at its last address, pinned or not.
- Gormlin remembers your open tabs, their order, the active tab and recently closed tabs between runs, and brings them back at the next start. Secure tabs are never saved or restored.

### Answer tabs

When you ask an agent about a page from the address field (see below), the answer opens in its own tab at the end of the strip, labelled "Answer", followed by its state. It is not a web page; it is the agent's reply with its sources.

## The address field

One field does three jobs. The button at its left says which one is active: **Page**, **Ask** or **Command**. Press Tab in the field (or click the button) to cycle through them. The field's placeholder changes with it.

- **Page** (the default): type an address or search words. Something that looks like an address (it has a scheme, or a dot and no spaces) navigates there. Anything else offers a search with your search engine. Suggestions appear in groups headed NAVIGATE (open tabs, bookmarks, history), SEARCH and COMMAND.
- **Ask**: start with `@` and an agent's name, for example `@name why is this slow`, or type a question and pick an "Ask ... about this page" suggestion. The agent reads the page you are on and replies in an answer tab. With nothing after the name it asks for a summary. See [Chat](chat.md) for the agents themselves.
- **Command**: start with `>` and pick a command: Reload page, Stop loading, Go home, Open new tab, New secure tab, Reopen closed tab, Pin current tab.
- Start with `/` to force a search.

Press Ctrl+L to jump into the field; Escape puts the page's address back. The Back, Forward, **Reload** (it becomes **Stop loading** while a page loads), and **Home** buttons sit to its left. Home opens the Homepage set in [Admin](admin.md) under General, Browser. The search engine is set there too, as **Search engine URL prefix**.

A padlock appears in the field for https pages. For a secure tab it shows a **Secure** badge instead.

If the Browser says "Browser input is unavailable until human ownership is observed," an agent is driving. See [Agent control](#agent-control-and-take-the-wheel).

## Find in page

Press Ctrl+F. A **Find in page** bar opens with the match count ("3 of 12", or "No matches"). Enter goes to the next match, Shift+Enter to the previous one, and the **Prev** and **Next** buttons do the same. Press Escape or **Close** to close it. Switching tabs closes it.

## Zoom

With focus in the Browser, Ctrl+Plus, Ctrl+Minus and Ctrl+0 zoom the page, not Gormlin itself. While a tab is zoomed, a percentage badge sits in the address field; click it to reset (**Reset zoom**, Ctrl+0). When you are outside the Browser, the same keys change the size of Gormlin's own interface.

## Right-clicking a page

Right-click a web page for Chrome's menu, with the items that fit where you clicked:

- **An empty part of the page**: **Back**, **Forward**, **Reload**, and **View page source**, which opens the page's source in a new tab. Ctrl+U (Cmd+Option+U on a Mac) does the same with focus in the page or the Browser toolbar, unless the page uses that key itself.
- **Selected text**, on the page or in a field: **Copy**, and **Search the web for "..."**, which opens a new tab searching your search engine (the **Search engine URL prefix** in Admin, General, Browser) for the selection.
- **A text field**: Chrome's edit commands (**Undo**, **Redo**, **Cut**, **Copy**, **Paste**, **Paste as plain text**, **Select all**) and, on a misspelled word, its spelling suggestions and **Add to dictionary**. The Spell check and Writing direction submenus are not shown.
- **A link**: **Open link in new tab** and **Copy link address**.
- **An image**: **Copy image**, **Save image as...** (not in a secure tab) and **Copy image address**.
- Every page's menu ends with **Gormlin Home**, which loads Gormlin Home in that tab.

A tab opened from a secure tab's menu is a secure tab. Chrome's other page items, such as Save as, Print, Cast, Translate and Inspect, are not offered.

## History and the library

### Trail (history)

The sidebar on the left of the Browser is the **TRAIL**. It lists pages you have visited, newest first, with how many times and when. It also lists the questions you asked and the answers you got.

- Click a page to go to it.
- The small x beside a page removes it from history.
- **Clear history** asks you to press it again ("Confirm: clear all history") before it deletes everything. There is no undo.
- Ctrl+H, or the **Show history** button when the sidebar is collapsed, opens it. Drag its edge, or use the arrow keys on the edge, to resize it. Its default width and whether it starts collapsed are Admin settings under General, Browser.

### Bookmarks

- The star in the toolbar is filled when the page is bookmarked, however long ago you saved it. Click the empty star (**Bookmark current page**) or press Ctrl+D (Cmd+D on a Mac) to save the page. Ctrl/Cmd+D on a page that is already bookmarked keeps the bookmark; only a click on the filled star (**Remove bookmark**) removes it. A blank page cannot be bookmarked.
- Ctrl+Shift+O, or **Bookmarks** in the Browser menu, opens the **BOOKMARKS** list, newest first, with a **Filter bookmarks** box. Click one to open it in the current tab; **Remove** deletes it.

History and bookmarks are kept between runs in Gormlin's memory store (the palace). See [Memory](memory.md).

### Site icons

Each tab's icon is fetched by Gormlin itself from the address the page names (http and https only). If the icon is missing or cannot be read, you see a placeholder.

## Downloads

When a page starts a download, Chromium's own **Save As** dialog asks where to put it, so the file goes wherever you choose.

The **Downloads** button (a tray icon, Ctrl+J) opens the **DOWNLOADS** panel. A badge counts downloads still running. Each row shows the file name, progress and status ("Choosing where to save", "Done, 4.2 MB", "Cancelled", "Failed ..."), and its buttons:

- **Open**: opens the finished file with the program your system uses for it.
- **Show in folder**: reveals it in your file manager.
- **Pause** / **Resume** and **Cancel** while it runs.
- **Clear finished** empties the finished rows.

The panel lists only downloads started since Gormlin launched (at most 100). Chromium keeps its own older records, which Gormlin cannot read. Chromium's own download bubble is switched off so this panel is the one place to look. Secure tabs cannot download at all.

## Page permission prompts

When a site asks for something such as your camera, microphone, location or notifications, a bar appears above the page, never over it: "**example.com** wants to use your camera." Four buttons answer it:

- **Allow once**: yes, this time only.
- **Always allow**: yes, and remember it for this site and permission.
- **Block**: no, and remember it.
- **Not now**: no for now; the site will ask again.

If other tabs are waiting on a prompt you see a note counting them. The prompt for a hidden tab waits until you switch to it.

A site you allow to know your location gets it from your computer's own location service, the one other apps use:

- **Windows**: Windows location, under Settings > Privacy & security > Location. Location services and "Let desktop apps access your location" must both be on. If Windows asks whether Gormlin may use your location, answer that too.
- **macOS**: Location Services. The first time a site asks, macOS asks whether Gormlin may use your location.
- **Linux**: the desktop's location service, through xdg-desktop-portal and GeoClue (on GNOME, **Location Services** under Settings > Privacy). Chromium's Google location service is not used.

On Windows and Linux, when the system will not give a position, the location prompt says so under its buttons: "Location is turned off for apps in your system settings, so the site will get no location even if you allow it." On Windows an **Open location settings** button opens that settings page; turn location on there, then answer the prompt. On Linux, when xdg-desktop-portal or GeoClue is missing, the note reads "This computer has no location service running for apps ...". A site you have already allowed does not ask again, so while location is off it gets no position and no note appears.

A link to another application, such as an email address or a meeting link, asks the same way: "**example.com** wants to open Mail." with **Open Mail**, **Always open**, **Never** and **Not now**. The page stays where it was. A link the page opens in a new tab or window asks on the page's own tab and opens no tab or window, so no empty tab is left behind. The same goes for a blank tab or window the page opened and then sent to such a link: the page's own tab asks, and the blank tab or window closes. A tab or window that had already shown a page of its own stays open. When no application on your computer handles the link, nothing is shown.

Saved answers are listed under **Site permissions** in the Browser menu ("Saved site permissions"), each with **Forget**, which makes the site ask again. The same list is in [Admin](admin.md) under Tools & Sandbox, in the Security section, headed "Site permissions".

Pop-up windows a page opens are attached to its tab. A note says how many are open and from where, and they close with the tab.

## JavaScript and page dialogs

<!-- recheck: js-dialogs -->
When a page shows an `alert`, `confirm` or `prompt`, Gormlin shows it over the page: "**example.com** says" with the page's text, **OK**, and **Cancel** for a confirm or a prompt. Enter answers OK and Escape answers Cancel. A dialog on a tab you are not looking at waits for that tab.

A page with unsaved work, such as a half-filled form or an unsaved editor, can ask before you leave it. Gormlin then shows "**Leave this page?**" with the page's message (or "Changes you made may not be saved."), **Leave** and **Stay**. Reloading such a page asks "**Reload this page?**" with **Reload** and **Stay**.

- **Closing a tab asks first**: the close mark, Ctrl+W (Cmd+W on a Mac), **Close tab** and **Close other tabs**. **Leave** closes the tab. **Stay** keeps the tab with everything typed in it. A tab that asks while you are looking at another comes to the front so you can answer it; with **Close other tabs**, each tab that asks comes up in turn. Tabs with nothing to lose close without asking.
- **Quitting asks every tab the same way.** On Windows and Linux, closing the Gormlin window asks each open tab; the window closes once every tab has agreed. **Stay** on any tab cancels the quit: Gormlin stays open and usable, the tab you stayed on keeps its work, and tabs that had already closed are in **Reopen closed tab**. On a Mac, if such a prompt cancels a quit, Gormlin stays open and usable; a later quit starts fresh.
- When an agent closes a tab that asks, the question is the agent's to answer while it has the wheel. Take the wheel to answer it yourself.
- File-chooser dialogs the page opens are Chromium's own.

## Secure tabs

A secure tab is for sites you need to keep away from everything else in Gormlin: an internal claims portal, say, where an agent, a screenshot or a saved history entry must never leak what is on the page. Open one with the lock-with-plus button, Ctrl+Shift+N, or **New secure tab** in the tab menu or Browser menu. It shows a lock icon, a **Secure** badge in the address field, and a status line under the toolbar.

### What a secure tab keeps apart

- **Agents cannot see or drive it.** No read, click, typing, screenshot, tab listing or any other action. An agent that tries gets "This is a secure tab; agents can't read or drive it." The same goes for page text, structure, URL, title and form data.
- **Nothing from the page is saved.** You cannot bookmark a secure page or ask an agent about it, and secure tabs are not restored after a restart or offered by Reopen closed tab.
- **No downloads.** If a page tries, you see "Downloads are off in secure tabs."
- **Its own profile.** A secure tab uses a separate in-memory browser profile. Cookies, site data and caches never touch your disk (except through the sealed cookie jar below). They are thrown away when the last secure tab closes, so the next secure session starts empty.
- **Kept out of screen capture and sharing.** On Windows, the whole Gormlin window is excluded from screen capture while a secure tab is the one on stage. On a Mac only the secure page itself goes blank in a share; see [Sharing your screen on a Mac](#sharing-your-screen-on-a-mac). On Linux this is not available, so do not rely on it.

### Reach (which sites it may open)

The status line under the toolbar says what a secure tab may reach. The text is the host's own:

- "Reach: unrestricted (SSO not configured)": no sign-on is set up, so a secure tab opens any site.
- "Reach: signed in, 3 sites": you are signed in and these many sites are allowed. While you sign in again, it adds "signing in again".
- "Reach: sign-in pages only (signing in to SSO)": a sign-in is under way. Only the sign-in pages load until it finishes.
- "Reach: none (restoring your SSO sign-in)": Gormlin is restoring your saved sign-in. Only the sign-in pages load until it finishes.
- "Reach: none (SSO sign-in expired)": your sign-in ran out. Sign in again; only the sign-in pages load until you do.
- "Reach: none (signed out of SSO)": sign-on is set up but you are signed out. Only the sign-in pages load.
- "Reach: none (secure browsing settings are invalid)": fix them in Admin.

A site outside reach does not load; the tab shows a "Blocked in secure tab" page and a notice naming the site and why, for example "This site is not in your SSO reach." or "You are not signed in to SSO". Reach is checked on every navigation, so changing it in Admin takes effect with the next page you open, with no restart.

### Cookies and history

What a secure session remembers depends on whether SSO is configured, decided when the session starts (the first secure tab opens):

- **SSO configured (sealed):** persistent cookies are saved to a sealed, encrypted jar and restored next time, so you stay signed in to your sites. Pages you visit appear in history. If the sealed jar cannot be opened (for example, the OS secret store is unavailable), cannot be read, or its cookies cannot be restored into the session, the status line says "Secure tab cookies are kept in memory only and end when the last secure tab closes" and why instead; the jar on disk is left unchanged and nothing is ever written in plain text.
- **SSO not configured (incognito):** the status line says "Incognito: nothing from secure tabs is kept; cookies and site data end when the last secure tab closes (SSO not configured)." No history and no cookie jar.

## Single sign-on (SSO)

SSO is how a secure tab knows who you are and so which sites you may reach. Gormlin supports OpenID Connect: Microsoft Entra ID, and a local Keycloak for testing. Setup is in [Admin](admin.md) under **Secure browsing**.

### Setting it up

1. In your identity provider, register Gormlin as an application. **Secure browsing** shows the exact values to enter, each with a **Copy** button: Platform, Redirect URI, the manifest key (for Entra), and the scopes requested. The redirect is a loopback address on your own computer; Gormlin picks a fresh port for each sign-in and the provider ignores the port.
2. Under **Identity provider**, enter the **Issuer** (for Entra, `https://login.microsoftonline.com/<tenant id>/v2.0`) and the **Client ID**, the application's ID.
3. Under **Reach**, press **Add role** and list the sites each role may open in a secure tab. A role is an app role's Value from the provider. Origins are `https://host` or `https://host:port`, one per line, with no path.
4. Press **Save secure browsing settings**. The next secure-tab navigation uses them.

A person reaches the sites of every role they hold. The identity provider's own sign-in pages are always reachable. With no roles, or none listing any site, a signed-in person reaches only the sign-in pages. Groups are not used; assign app roles.

### Signing in

Press **Sign in** in Admin. Gormlin opens the provider's sign-in page in a secure tab and switches you to the Browser; finish it there. The sign-in times out after 5 minutes; **Cancel sign-in** stops it earlier. When it completes, Admin shows your name, username, roles, when the token expires (renewed automatically) and the sites you can reach.

The session stays alive in the background. Gormlin renews it before it expires, and across a restart it renews from a sealed copy of the refresh token. If renewal fails for good you are signed out and the status line changes. **Sign out** clears it and removes the sealed copy. Changing the issuer or client ID signs you out.

If your company's sign-on passes through another provider (ADFS, Okta, Ping), that provider's address is not an allowed sign-in page yet, so a signed-out secure tab blocks it. There is no setting for extra provider addresses.

## Agent control and "Take the wheel"

An agent can browse with these actions: navigate, new tab, back, forward, reload, stop, home, list, switch and close tabs, read the page (text or elements), read the accessibility tree, audit accessibility, measure contrast, click, type into a field, select an option, scroll, screenshot, and run a script. Page text an agent reads is treated as untrusted.

When an agent reads the page it sees form fields as they are now, the way you see them: what is typed in a text box or text area (not what the page first put there), the option chosen in a list and whether a checkbox or radio button is ticked. Some fields are never read, so what is in them is never sent to the agent's provider: passwords, hidden fields, file pickers, fields the page marks as card details, one-time codes or passwords, and fields the page shows as dots. The agent is told such a field exists and why it was not read.

Only one party types and clicks at a time. While the human owns input, the address field and buttons work normally and agents wait. When an agent starts a browser action it takes ownership and you see a banner under the toolbar, "Browser input ownership":

- "**name is browsing**" (for the main agent, "prime is browsing"), plus a line of progress such as what page it is reading.
- Other states read "Human controls input", "Input ownership changing" and "Browser input unavailable".
- "Earlier browser actions may still finish." appears when Gormlin could not confirm a final action's result.

The banner's buttons:

- **Take the wheel**: take input back now, without waiting. Agents stop auto-driving the Browser, so none grabs the wheel again until you press **Allow agent**.
- **Stop agent**: end the agent's current run. It is greyed out ("No agent is driving this browser") when nobody is driving.
- **Watch it work**: hand the wheel back to the agent whose action you took over, so it continues from where it was. It shows only while that is still possible.
- **Allow agent**: shown while you hold the wheel with agent driving switched off. It lets agents drive again.

**Take the wheel** and **Stop agent** are also in the Browser menu (the three-line button at the far right of the toolbar, under COMMAND). The menu has **Reopen closed tab**, **Pin this tab**, **Bookmarks**, **Site permissions** and **Stop loading** as well.

### What agents can reach

Agents never see secure tabs, as above. For other pages, the destinations an agent chooses (an address it navigates to or opens) go through its egress policy, set per agent in [Admin](admin.md) under Tools & Sandbox, Security, **Agent egress**:

- **Default: block only link-local, cloud-metadata and Gormlin's own ports**.
- **Also block loopback and private (LAN) addresses**.
- **Allow only the hosts listed**: an allowlist, **Allowed hosts, one per line**, each a bare host or `host:port`.

A refused address fails the action with the rule that stopped it. This applies to what an agent chooses, not to what you type.

## Sharing your screen on a Mac

On macOS each normal page lives in its own window, so a screen-share picker could otherwise offer many Gormlin windows. Gormlin mirrors the shown page into the main window instead. The picker lists one Gormlin window, and sharing it shows whatever you see: Chat or the page. The separate page windows are excluded from capture.

Secure pages are never mirrored. They keep their own excluded window, so a share shows their area blank. If Gormlin cannot mirror a page, that page's own window stays shareable.

## Site tools (WebMCP)

Some websites offer tools an agent can call. The toolbar shows **Site tools (N)** when the current page reports any; click it for **SITE TOOLS**: each tool's name, whether it is read or write, and its grant: "Asks first", "Always allowed", "Changed since allowed, asks first" or "Denied". The page's own claims about a tool ("site claim: read-only") are labelled as claims, because a site can misstate them. If the page cannot offer tools, the panel says why. **Forget** removes a stored decision, unless `gormlin.json` supplies it.

When an agent wants to run a site tool, **Allow this site tool to run?** appears. It shows the site, tool, tab and conversation, exactly what the agent will send, and what the site wrote about the tool. Nothing runs until you choose:

- **Allow once**.
- **Always allow on** that site (not offered for tools the site calls consequential, which ask every time).
- **Deny**, which is remembered for that site and tool.

Escape and clicking outside do not answer. An unanswered prompt expires, the call fails, and nothing is remembered. If a tool changed since you allowed it, the dialog says so and asks again. Site tools only run for an agent while agents are permitted to drive the Browser.

If a page asks you to do something in the Browser itself, a banner "A site needs you in the Browser" appears with **Show browser** and **Decline**.

## Extensions

The puzzle-piece button opens **EXTENSIONS** for the browser profile. **Add from folder...** installs an unpacked extension. Each row has an **On** switch, **Options** when the extension has a page of them, and **Remove** (which asks "Remove ...?" first).

## Related pages

- [Chat](chat.md) for the agents you ask and the conversations that drive the Browser.
- [Admin](admin.md) for Secure browsing, Security and General settings.
- [Keyboard](keyboard.md) for every shortcut.
- [Troubleshooting](troubleshooting.md) if the Browser shows "Browser host unavailable".
