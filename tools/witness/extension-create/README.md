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
8. Select Home in a private tab or click **Create incognito window without a
   URL**. Check that its dark Home describes the private session and that
   **Agents can read this tab** starts on. Turn it off and ask the agent to use
   `browser read_page` on the active private tab. Check the private access
   refusal, then turn it back on and repeat the read. In Admin, turn off
   **Agents can read private tabs** and create another private tab. Verify its
   Home switch starts off and the earlier tab keeps its own setting. Return to
   the sibling tab and confirm its input and page reads still work.
