# CEF pin

`pin.json` records the selected CEF/Chromium/API versions, the official
per-platform minimal archives, their hashes and sizes, and the exact CEF
LICENSE/CREDITS bytes used by packaging. Fetchers, builds and package manifests
consume it. Compile SDKs are staged side by side in the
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
node tools/cef/pin.mjs update 156.0.30  # checks hooks, then rewrites pin.json
```

`check` reads the official CEF build index and prints the newest build on the
pinned Chromium line and the newest stable build, each with its three platform
artifacts. `update <cef_version>` checks the custom source hooks against the
candidate sources. It then downloads the three minimal archives, checks them
against the index SHA-1 and size, computes SHA-256, extracts the LICENSE/CREDITS
hashes, and rewrites `pin.json` (API version is the CEF major times 100).

`.github/workflows/cef-update.yml` runs this daily and opens a PR with
per-platform SDK compatibility build results. The macOS build applies the RLZ
patch to the framework copied for the compatibility build. The native witness
uses a runtime built from the candidate sources with Gormlin's patches.

## Custom hooks to re-check on a pin update

| Hook | Dependency | Upgrade check |
| --- | --- | --- |
| macOS RLZ suppression (`tools/cefnobrand`) | Two occurrences of `Google/Google Chrome Brand.plist` in the framework executable | The macOS build patches its private framework copy and fails unless it replaces both occurrences. |
| Original page-popup adoption | `OnBeforePopup` supplies the pending client and `window_info`; the original `WebContents`, opener context, native child or popup view survive through `OnAfterCreated`. | `check-hooks` reads the candidate CEF sources and checks argument flow, HWND and Views routes, and callback order. |
| Extension browser creation (`extension-create.patch`) | Chromium routes `tabs.create` and `windows.create` before showing the selected window. The CEF hook passes the original browser and the API's identity to Gormlin. | `check-hooks` checks each patch hunk on the candidate source after CEF's own patches. The custom runtime must export `cef_gormlin_set_extension_create_hooks`. |
| Browser branding (`branding.patch`) | Chromium's reduced UA layout and Client Hint brand list, the CEF child switch propagation path, and CEF's symbol exports. | `check-hooks` checks each patch hunk on the candidate source after CEF's own patches. The custom runtime must export `cef_gormlin_branding_snapshot`. |

The extension hook routes implicit `tabs.create` and single-tab normal
`windows.create` calls in the Browser pane's content profile on Windows and
macOS. Explicit window placement, opener/split/index/pinned placement, and
native window options keep Chromium's usual routing. Linux reports the pane
as unavailable for this route. The host's decision receipt includes both the
Chromium ID and the corresponding strip ID when a tab is projected.

Run `node tools/cef/pin.mjs check-hooks` to repeat the source checks on the
current pin. If the check fails, inspect the reported method or patch hunk,
refresh the affected hook, and exercise it using the native Browser witnesses
in `tools/witness`.

## Building the custom CEF runtime

1. Prepare an isolated source checkout using CEF's
   [branch build instructions](https://chromiumembedded.github.io/cef/branches_and_building).
   Read `node tools/cef/pin.mjs report` for the CEF commit (`+g...`) and Chromium
   tag. Let `automate-git.py` sync those exact revisions with `--checkout`,
   `--chromium-checkout`, `--no-build`, and `--no-distrib`. Select the platform
   toolchain and GN settings from CEF's automated build setup for the pin.
2. Generate CEF projects with `cef_create_projects.bat` or
   `cef_create_projects.sh` from `chromium/src/cef`. This applies CEF's upstream
   patches. From the Gormlin checkout, run:

   ```sh
   node tools/cef/pin.mjs apply-hooks /path/to/chromium/src --check
   node tools/cef/pin.mjs apply-hooks /path/to/chromium/src
   ```

3. Build the appropriate `out/Release_GN_x64` or `out/Release_GN_arm64`
   configuration with `autoninja -C <output> cefclient`. Also build `bootstrap`
   and `bootstrapc` on Windows and `chrome_sandbox` on Linux, as the upstream
   automation does. From `chromium/src/cef/tools`, use
   `python3 make_distrib.py --output-dir <dir> --ninja-build --minimal --allow-partial --no-archive`
   with `--x64-build` or `--arm64-build` as appropriate.
4. Set `GORMLIN_CEF_HOOK_DIST` to the absolute path of the generated directory
   containing `include` and `Release`, then run the platform's Gormlin build
   script. Use a fresh output path on Windows when switching runtime builds.
   The script verifies the CEF/Chromium versions and both exported hooks before
   staging the custom runtime. The compile include path remains the verified
   SDK from `pin.json`. The Windows and macOS release packagers verify those
   exports before packaging.

   For a standalone runtime check, run
   `node tools/cef/pin.mjs verify-hook-dist <platform> <distribution-root>`.

From the Gormlin root, on Windows:

```powershell
$env:GORMLIN_CEF_HOOK_DIST = 'C:\path\to\cef_binary_windows64_minimal'
New-Item -ItemType Directory -Path dist\hooks -Force | Out-Null
.\tools\build.ps1 -OutputPath dist\hooks\gormlin.exe
$sdk = node tools/cef/pin.mjs sdk-cache-path windows-x64
$build = go run ./tools/buildversion
.\tools\release\package-windows.ps1 -Version '<release-version>' -BuildVersion $build `
    -ExePath dist\hooks\gormlin.exe -CefPath dist\hooks\cef `
    -CefNoticePaths @("$sdk\LICENSE.txt", "$sdk\CREDITS.html")
```

On Apple Silicon:

```sh
GORMLIN_CEF_HOOK_DIST=/path/to/cef_binary_macosarm64_minimal sh tools/build-macos.sh
sdk=$(node tools/cef/pin.mjs sdk-cache-path macos-arm64)
sh tools/release/package-macos.sh dist/Gormlin.app LICENSE \
    "$sdk/LICENSE.txt" dist/packages "$sdk/CREDITS.html"
```

On Linux x86-64, use the portable directory printed by the build:

```sh
GORMLIN_CEF_HOOK_DIST=/path/to/cef_binary_linux64_minimal sh tools/build-linux.sh
```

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
