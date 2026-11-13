# Unit E: location returns a position after Allow

Row `baseline--page-capabilities#3`. Nothing was launched (brief rule 9), so no system has been witnessed in the real window.

## State

- **Linux: fixed in code, not witnessed.** Chromium now reads page positions from the desktop location portal (xdg-desktop-portal, which asks GeoClue) instead of its Google network provider. The location prompt also says when the desktop's location service is off or missing.
- **Windows: fixed in code, not witnessed.** Positions already came from Windows location. What was missing was an explanation: when Windows location is off for Gormlin, the location prompt now says so and has an **Open location settings** button.
- **macOS: unchanged.** Chromium uses Core Location there and macOS shows its own prompt. There is no system-off note on macOS (see Still open).

## Cause

- **Linux.** In Chromium 156, `LocationProviderManagerMode` defaults to `NetworkOnly` everywhere except Mac (`HybridPlatform`) and Windows (`PlatformOnly`). Source: `services/device/public/cpp/device_features.cc` at tag 156.0.8078.88. The network provider needs a Google API key, and this CEF build has none, so every request failed with "position unavailable".
  - Chromium 156 does ship a Linux system provider, `location_provider_linux_portal.cc` (portal `org.freedesktop.portal.Location`), but it is only used in `PlatformOnly` mode.
  - I checked the pinned Linux `libcef.so` in WSL: it contains `org.freedesktop.portal.Location`, `location_provider_linux_portal` and `LocationProviderManagerMode`.
  - Gormlin's Linux switches (`internal/browser/cef/shim_process_switches_linux.c:13` before the change) never selected that provider.
- **Windows.** In 156, Chromium uses the WinRT provider (`PlatformOnly`). When Windows denies location, Chromium's `GeolocationPermissionContextSystem` turns the site's ALLOW into BLOCK (`components/permissions/contexts/geolocation_permission_context_system.cc`), so the site fails right after Allow. Gormlin's prompt (`frontend/src/browser/BrowserPageAccess.tsx:35-43` before the change) never said why.

## Change

- **Linux provider.**
  - `internal/browser/cef/shim_process_switches_linux.c` now appends `enable-features=LocationProviderManager:LocationProviderManagerMode/PlatformOnly` to every CEF process. Any value already on that switch is kept.
  - `internal/browser/cef/shim_callhome_switches.c` gains `shim_append_switch_list`, which keeps the existing value and appends ours. The call-home loop now uses it too; its behaviour is unchanged.
  - `internal/browser/cef/shim_process_switches.h` declares the two new functions.
  - New `internal/browser/cef/location_provider_linux.go` reads the shim's string.
  - `internal/browser/cef/host_linux.go` adds `location_provider` to the `cef.host.start` receipt.
  - `PlatformOnly` has no network fallback, so on Linux Chromium sends no location request of its own.
- **System check (new package `internal/oslocation`).**
  - `oslocation.go`: the shared types.
  - `access_windows.go`: calls `AppCapability("location").CheckAccess`, the same WinRT question Chromium asks (pure Go, through combase). `OpenSettings` opens `ms-settings:privacy-location`.
  - `access_linux.go`: opens and immediately closes a portal Location session. The portal answers `NotAllowed` when location services are off and `ServiceUnknown`/`UnknownMethod` when there is no portal or it has no location interface. It then checks whether GeoClue is running or can be started on the system bus.
  - `access_other.go`: on macOS, `Checks = false`.
  - `settings_other.go`: a stub for systems with no settings page to open.
- **Wire.**
  - `internal/seam/wire_browser_state.go`: `BrowserPagePermission` gains `system_location` (`'off' | 'no_service'`) and `system_location_settings`.
  - `internal/seam/wire_browser_actions.go`, `internal/bridge/browser_page_access.go`, `internal/bridge/route_browsercontrol.go`: new action `open_location_settings`.
  - I regenerated `frontend/src/bridge/generated/browser.gen.ts` with `go run ./tools/wiregen -surface browser`. That run also picked up another agent's Go-side bookmark changes already in the tree (`toggle_bookmark` became `bookmark_add`, and `BrowserTab.bookmarked`). I told fix-D-bookmark-star.
- **Host wiring.**
  - New `cmd/gormlin/browserpagelocation.go`: `checkSystemLocation` runs the check in a goroutine (off the event path) for any request that includes location. If the system refuses, it marks the waiting prompt and posts state. `openLocationSettings` opens the settings page.
  - `cmd/gormlin/browserpagepermission.go` calls `checkSystemLocation` from the prompt branch and from the stored-allow branch (the latter only logs).
  - `cmd/gormlin/browsercontrol.go` handles the new action.
- **UI.**
  - `frontend/src/browser/browserPageAccessState.ts`: `systemLocationNote` holds the note text.
  - `frontend/src/browser/BrowserPageAccess.tsx`: the note sits under the prompt's buttons, plus the **Open location settings** button when `system_location_settings` is true.
  - `frontend/src/browser/BrowserPageAccess.css`: `.browser-page-access__system` puts the note on its own line.
- **Manual.** `docs/manual/browser.md`, under "Page permission prompts": where each system gets the position, what the note says, the Windows button, and that an already-allowed site gets no note.

## Checks run

- **Windows build, all changed packages:** `gocheck.ps1 -C ... build ./cmd/gormlin ./internal/bridge/ ./internal/seam/ ./internal/oslocation/ ./internal/browser/cef/` exits 0.
  - The first two attempts failed in files I did not touch (another agent mid-edit: `getActiveHost` undefined in cef, `deps.ShellPointerDown` in bridge). The retry passed.
- **Linux build:** `go build ./internal/browser/cef/ ./internal/oslocation/` in WSL, from this checkout, with the pinned Linux CEF SDK headers and `GOPROXY=off`, exits 0. This covers `shim_process_switches_linux.c`, `shim_callhome_switches.c`, `host_linux.go`, `location_provider_linux.go` and `access_linux.go`.
- **Vet:** `go vet ./internal/oslocation/` passes for windows, linux and darwin (`CGO_ENABLED=0`). `gofmt -l` prints nothing for every changed Go file.
- **Frontend:** `npx tsc --noEmit` in `frontend` exits 0.
- **Real WinRT call on this PC:** a throwaway probe (now moved to the scratchpad) ran `oslocation.Check()` three times and got `{State:available Cause:allowed}` each time. This shows the call works. The "off" answer was not produced: that would mean changing this PC's Windows settings.

## See it work

Test page: any page that asks for a position. For example, https://www.openstreetmap.org, then the "Show My Location" button on the map; or the MDN Geolocation API live example.

**Linux (GNOME or any desktop running xdg-desktop-portal and GeoClue):**

1. Start the new build. The `cef.host.start` line must carry `location_provider=enable-features=LocationProviderManager:LocationProviderManagerMode/PlatformOnly`.
2. In Settings > Privacy, turn **Location Services** on. Open the test page and ask for the position.
3. The bar reads "**openstreetmap.org** wants to know your location." Click **Allow once**. The map must centre on where you are, and GNOME's top bar shows the location-in-use icon.
   - Logs: `browser page permission awaiting operator` (permissions `[location]`); `browser page location system check` with `system_location=available` and `cause=geoclue_running` or `geoclue_activatable`; `browser page permission decided` with `action=page_permission_allow_once`.
4. **Failure:** turn Location Services off and open the page in a new tab (Allow once ends when the page navigates). Ask again. Under the buttons the prompt must say "Location is turned off for apps in your system settings, so the site will get no location even if you allow it." There is no button on Linux.
   - Log: `browser page location unavailable from system` with `system_location=off`, `cause=portal_location_services_disabled`, `effect=site_gets_no_position_after_allow; prompt_notes_it`.
5. **Recovery:** turn Location Services back on, reload, ask again, click Allow. You get a position.
6. **Missing service:** on a desktop without xdg-desktop-portal or GeoClue, the note reads "This computer has no location service running for apps ...".
   - Log `cause` is `portal_not_running`, `portal_has_no_location` or `geoclue_not_installed`.

**Windows:**

1. In Settings > Privacy & security > Location, turn on Location services and "Let desktop apps access your location". Ask for the position on the test page and click **Allow once**. You get a position.
   - Log: `browser page location system check` with `system_location=available`, `cause=allowed`.
2. **Failure:** turn "Let desktop apps access your location" off, reload, and ask again. The prompt shows the note and an **Open location settings** button.
   - Log: `browser page location unavailable from system` with `cause=denied_by_user` (or `denied_by_system` when Location services itself is off) and `settings_page=true`.
3. Click **Open location settings**. Windows Settings opens on the Location page.
   - Log: `browser location settings opened`. On failure: `browser location settings open failed` with `effect=system_settings_not_shown`.
4. **Recovery:** turn the setting on, come back and click **Allow once**. You get a position.

**macOS:** behaviour is unchanged. Allow, then macOS's own Location Services prompt for Gormlin, then a position.
- Log: `browser page location system check` with `system_location=not_checked`.

## Not compiled here

- macOS: `internal/browser/cef/shim_callhome_switches.c` (shared C, compiled for Windows and Linux but not on a Mac) and `internal/oslocation/access_other.go`/`settings_other.go` (vetted with `GOOS=darwin CGO_ENABLED=0` but not built on a Mac).
- Linux files were compiled in WSL as described above, but not run.

## Still open

- **No witness on any system.** The Linux fix rests on Chromium 156's source plus the strings in the pinned `libcef.so`. It needs a run on a Linux desktop, and the Windows note needs a run with location switched off.
- **macOS has no system-off note.** Gormlin does not read Core Location's authorisation state, so a site allowed while Location Services is off for Gormlin fails with no explanation from Gormlin.
- **macOS network fallback (a decision for you).** Mac's default `HybridPlatform` switches to Chromium's Google network provider when Wi-Fi is off. That provider has no key here, so it fails, but it still sends a request to `www.googleapis.com/geolocation/v1/geolocate`. Setting `PlatformOnly` on macOS as well would stop that request; I left macOS alone because it was marked working and I could not test it.
- **A site already set to Always allow** asks Gormlin nothing (Chromium holds the allow), so when system location is off no note can appear. The manual says so. The stored-allow path that does reach Gormlin only logs.
- **The Windows note is computed when the prompt appears.** After you turn location on in Settings, the note stays until the prompt is answered. Allow then works, because Chromium 156 watches the Windows setting (`kWinSystemLocationPermissionEventBased` is on by default), but that was not witnessed.
