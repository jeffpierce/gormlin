# Native extension window witness

1. Record the joined executable's `--version` and process ID. Run that build with
   `--log-level=info --debug=browser` and a fresh witness `--data-root`. Open the
   Browser pane and keep its shell visible.
2. From the worktree root, run `node tools/witness/extension-create/fixture.mjs`.
   Copy its loopback URL. Open that URL in the Browser pane as the sibling tab.
3. Open **Extensions**, click **Add from folder...**, and select
   `tools/witness/extension-create`. In the **Extension creation witness** row,
   click **Options**. Paste the loopback URL into **Fixture server URL**. Record
   the visible native windows before the first call.
4. Click **Start delayed request** in the sibling tab. Switch back to the
   controls within eight seconds and click **Call chrome.tabs.create**. Confirm
   that the matching target appears in the Browser pane with the same full URL
   shown in the controls. Check the taskbar and window switcher for a separate
   Chromium window. Return to the sibling tab, verify **Request completed**, and
   click **Check sibling input** to see its counter increment. Compare the
   fixture's request start and completion timestamps with the adoption receipt
   to confirm the request was pending during the adoption.
5. Repeat with **Call chrome.windows.create**. Click **Call chrome.tabs.create
   without a URL** and verify Gormlin opens Home after about one second. Click
   **Create blank tab, then call chrome.tabs.update** and verify the new tab
   opens the URL printed in the controls. Check the window switcher after each
   call.
6. From the witness data root's `logs/gormlin.log.jsonl`, keep the INFO
   `browser extension window adopted` entry for each call. Match by the click
   time and record the source browser ID, new Gormlin tab ID, profile, timing,
   and effect. Blank creates also report the settle duration and outcome. The
   `tabId` in the controls identifies the original Chrome browser's tab. That
   ID expires when the native source closes.
7. Click **Call chrome.windows.create for an incognito window**. Check for the
   private marker on the Gormlin tab, `profile=private` on the adoption receipt,
   and no separate Chromium window in the window switcher. Chromium may omit
   the incognito IDs from its API reply. Click **Set witness cookie**. Open the
   target URL in a normal tab and use the incognito button again. The normal
   tab should say **Witness cookie absent** and the second private tab should
   say **Witness cookie present**. Close all private tabs, repeat the incognito
   call, and check that the fresh tab says **Witness cookie absent**.
8. Click **Create incognito window without a URL**. Check that no separate
   incognito window appears during the roughly one-second wait for Home. Match
   `browser extension private window hidden` to `browser extension window
   adopted` by source browser ID. Check that the dark Home describes the
   private session and that **Agents can read this tab** starts on. Turn it off
   and ask the agent to use `browser read_page` on the active private tab.
   Check the private access refusal, then turn it back on and repeat the read.
   In Admin, turn off **Agents can read private tabs** and create another
   private tab. Verify its
   Home switch starts off and the earlier tab keeps its own setting. Return to
   the sibling tab and confirm its input and page reads still work.

## Private page popups

Use the same server, fresh witness data root, extension controls, and browser
logging from the recipe above. Use the printed loopback origin for both
`/private-popup` and `/popup`.

1. Click **Create incognito window without a URL** and check that **Block
   popups in private tabs** is off on **Private Home**. Navigate that private
   tab to `/private-popup`, click **Set popup witness cookie**, then **Open
   popup**. The Browser pane should gain a private tab
   displaying **Popup witness cookie present** and **Opener available**. Check
   for no separate window in the window switcher. Open `/popup` directly in a
   normal tab and verify **Popup witness cookie absent**.
2. Close the first popup and return to the private opener. Click **Popup posts
   back and closes**. The popup should close itself and **Popup messages
   received** should increment in the opener.
3. In Admin, enable **Block popups in private tabs** and confirm the switch on
   **Private Home** reflects that value. Return to `/private-popup` in the
   private tab and click **Open popup**. Check for **Popup blocked in private
   tab** on the opener and confirm no new tab or window appears. Click **Allow
   popups in private tabs** on the notice and click **Open popup** again.
   Confirm the new private tab appears and the global switch is off in both
   places.
4. Set the opener's **Agents can read this tab** switch off on **Private Home**.
   Return to `/private-popup` and click **Open popup**. Select the new private
   tab and ask the agent to use `browser read_page`. Check the private access
   refusal and verify the popup's own Home switch is off.
5. Open `/private-popup` from a normal tab and click **Open popup**. Compare
   its popup placement and opener connection with the base build. Repeat with
   **Block popups in private tabs** on to confirm the setting only applies to
   private openers.
6. Match each click against `browser private popup opened` or
   `browser private popup blocked` in the witness log. Check the opener tab
   ID, target host, and the new tab ID on the open receipt. A setting change
   should record its old and new values and its source. Exercise a discarded
   private session with the real-CEF witness, keeping its refusal WARN and the
   tab list before and after the attempt.
