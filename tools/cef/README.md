# CEF pin

`pin.json` is the single checked-in source for the selected CEF/Chromium/API
versions, the official per-platform minimal archives, their hashes and sizes,
and the exact CEF LICENSE/CREDITS bytes used by packaging. Fetchers, builds and
package manifests consume it. Compile SDKs are staged side by side in the
platform user cache under the exact artifact name; changing the pin never
overwrites or deletes an older SDK. Build wrappers pass the selected SDK
include directory and an archive-SHA-256 compile-cache salt.

An SDK fetch verifies the archive SHA-1, SHA-256 and byte count (so a corrupted
or swapped download is never built), then the extracted artifact marker,
`CEF_API_VERSION_LAST` and the notice hashes, before promoting the SDK into its
artifact-keyed cache.

## Keeping up with Chromium

```sh
node tools/cef/pin.mjs check            # exit 0 up to date, 10 update available
node tools/cef/pin.mjs update 156.0.15  # rewrites pin.json, then commit it
```

`check` reads the official CEF build index and prints the newest build on the
pinned Chromium line and the newest stable build, each with its three platform
artifacts. `update <cef_version>` downloads the three minimal archives, checks
them against the index SHA-1 and size, computes SHA-256, extracts the
LICENSE/CREDITS hashes, and rewrites `pin.json` (API version is the CEF major
times 100). Then fetch the SDKs, build every platform, and commit. There is no
review or qualification ceremony: staying on the newest stable CEF is the
security posture.

`.github/workflows/cef-update.yml` runs this daily and opens a PR with
per-platform build results.

- On each pin change, check Chromium's `extensions/browser/api/management/management_api_constants.h` (`kUninstallCanceledError`) against the exact Cancel reply in `internal/browser/cef/extension_uninstall_test.go`.

## Trusted input

The host-injected click/key path must produce `isTrusted === true` events on a
real document. That is an integration test, not a gate:

```sh
GORMLIN_CEF_INPUT_PROBE=1 go test -tags ceftrustedinput -run TestHostInjectedInputIsTrusted -count=1 -v ./internal/browser/cef/
```

It needs a real CEF runtime beside the test binary and a display.

## Other commands

```sh
node tools/cef/pin.mjs report
node tools/cef/pin.mjs sdk-cache-path windows-x64
node tools/cef/pin.mjs verify-sdk windows-x64 "<path printed above>"
node tools/cef/pin.mjs verify-archive windows-x64 /path/to/cef-archive.tar.bz2
```

### Windows packaged sandbox

Windows builds use the pinned SDK's GUI `Release/bootstrap.exe` under the
selected executable name. The adjacent same-stem DLL is the Go c-shared
client; `RunWinMain` forwards the borrowed native sandbox pointer to the
same process's CEF execute/initialize calls. The bootstrap also requires
`chrome_elf.dll` next to the executable. Keep all three files and the existing
`cef/` runtime together when copying a dev build or shipping a ZIP. Do not
launch the DLL or move the launcher alone. CEF children and the app's own
relaunches continue using the same EXE; the Go runtime is already initialized
by cgo when native code calls the DLL export, and Go returns the exit code to
the bootstrap for native cleanup.

The SDK bootstrap checks that the executable, client DLL and adjacent
`chrome_elf.dll` are all unsigned, or have matching valid signers. CI uses the
published unsigned SDK to exercise an unsigned local ZIP. This is not a signed
release: stamp resources first, then sign the launch trio with the same
approved identity and verify the final ZIP. No signing credential is fetched
or created by the build. Do not publish an unsigned CI ZIP as a release.

The pinned-Go Windows CI job packages and extracts the real build, opens
Gormlin Home in a fresh profile, then reads the renderer token from outside
the process. It needs a normal broker and at least one Low/Untrusted renderer
with a restricted token or AppContainer, and rejects any observed renderer
that does not meet that threshold. GPU/utility tokens are recorded separately:
Chromium chooses utility sandboxes by service and not all services use the
renderer policy. This check does not certify each utility role. The existing
standalone trusted-input executable remains an input-semantics test and uses
its test-only bootstrap opt-out; it is not sandbox evidence.

Upstream: [CEF Windows sandbox setup](https://chromiumembedded.github.io/cef/sandbox_setup),
[pinned bootstrap source](https://github.com/chromiumembedded/cef/blob/8900448/libcef_dll/bootstrap/bootstrap_win.cc),
[resource utility](https://github.com/chromiumembedded/cef/blob/1052985ac244bba8c98b0b779cedfe33c992429e/tools/embed_resource.py).
