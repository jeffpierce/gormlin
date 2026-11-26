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
   without a URL** and verify that it creates a normal Gormlin new tab. Check the
   window switcher after each call.
6. From the witness data root's `logs/gormlin.log.jsonl`, keep the INFO
   `browser extension window adopted` entry for each call. Match by the click
   time and record the source browser ID, new Gormlin tab ID, host, timing, and
   effect. The `tabId` in the controls identifies the original Chrome browser's
   tab. That ID expires when the native source closes.
7. For the profile mismatch case, click **Call chrome.windows.create for an
   incognito window**. Check that the native incognito window stays visible
   with the requested page and the Browser pane's tab count stays steady.
   Capture the fallback WARN and its cause. Chromium may return empty IDs to
   a regular-profile extension. Use the visible window and receipt as evidence.
   If Chrome policy refuses the API call or CEF provides no fallback receipt,
   record that outcome separately.
