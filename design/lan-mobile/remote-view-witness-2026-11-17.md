# Remote workspace witness — 2026-11-17

The existing workspace was served to a browser from the production Windows
application, using an isolated data root. Chat continued against the same
conversation authority as the native window. This is a working LAN browser
capability; it does not claim pairing, public deployment, or security hardening.

## Assembled build

- Implementation: `ae8b2ee3`, version `0.1.96+ae8b2ee3`.
- Binary: `dist/gormlin-remote.exe`.
- SHA256: `4C549A9D838D9277E142348ED3F764AAFB55D2E91A65DC59A92E7BD365B255E8`.
- Data root: `C:/Users/jeffr/.gormlin/scratch/remote-witness-20261117`.
- Listener: `--remote-listen 0.0.0.0:8765`; LAN address `192.168.1.166`.
- Test conversation: `c3bd7b95a38d6aa9618c5b27d379800f`.
- Process logs: `<data-root>/logs/gormlin.log.jsonl`.

## Observed behavior

1. Sent a message through the browser composer; the native window independently
   displayed the same conversation and response. Reload retained the messages.
2. Closed the browser view during operation `f43be3718d91304e9456b202920fc3f2`.
   The native window continued receiving the accepted work after viewer retirement.
   Reopening the browser recovered the conversation.
3. Jeff selected `deepseek-v4.1-flash:cloud`. The browser asked for a marker from an
   earlier message; the real provider returned `BLUE-OTTER-731`.
4. Board, Jobs, and Admin loaded. Saved the test profile's person name as
   `Remote witness` through Admin; independently read that value in settings.json.
   Reload retained it.
5. Closed only the isolated host. The browser showed connection unavailable with
   socket close code 1001. Restarted the packaged host against the same data root;
   Retry restored Admin and its saved value.
6. WSL independently fetched `http://192.168.1.166:8765/` and received HTTP 200.
7. Chrome's responsive viewport measured 390 by 844 CSS pixels, with composer
   inside the viewport. Navigated to the LAN address over plain HTTP. Typed and
   sent through the visible composer using computer-use input. Operation
   `babcb23d2cf8e8cd53f184f9060d5a59` dispatched to the selected DeepSeek model.
   Its visible response was `BLUE-OTTER-731 LAN OK`.

## Follow-up correction and remaining boundary

Commit `1f1d2521` waits for browser HostReady before the diagnostics badge's first
read and retains a bounded failure code in diagnostics. TypeScript passed after
the change. The final package is built separately as `dist/gormlin-remote-final.exe`;
its build log is `dist/build-remote-final.log`.

Final package replay passed: version `0.1.97+1f1d2521`, SHA256
`04250A6858E54CCF72385DCCE5491F5BA6603173240AB29A625B773B1499E533`.
The production listener logged this version under process 43040. Reloading
Chrome at the LAN address restored the same conversation, including
`BLUE-OTTER-731 LAN OK`, and the composer at 390 by 844. Console reached
`bridge.reconnect` cause `ready`; the earlier diagnostics startup warning was
absent from the fresh visible console. Screenshot receipt:
`mcp-sTaHm_tbX4xwIzgxBN9EKB3eqWohrDECCLC0hXNPaQY.png`.

The phone-width witness used Chrome emulation, not a physical iPhone. The
regular running profile was not replaced during these observations. Activating
the regular profile requires closing its current host and starting the new
package with `--remote-listen 0.0.0.0:8765`, after releasing the isolated listener.
Omit `--data-root` for the regular profile. Do not run two hosts against that data
root at once. Pairing and hardening follow the demonstrated capability.
