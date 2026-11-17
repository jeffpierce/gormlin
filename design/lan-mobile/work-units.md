# LAN mobile work units — P05 sealed ownership

Authority: [lan-mobile.v1](../../contracts/catalog/lan-mobile.v1.md). Requirements live there; this file assigns construction and witnesses. Every row is a separate task, never a planning-group assignment. B01/B11 and B08/B09 are expanded below; original behaviors remain covered. A14 adds the missing public pairing form. No arbitrary row-count ceiling.

Base/import history is in the contract. P01–P04 files are historical pointers after P05. New code files <=300 lines; docs may exceed it. Existing files reaching the limit get a named extraction approved by prime before widening a write set, not silent extra ownership. No worker launches agents or further DAGs merely from this map.

Paths are repository-relative. “(new)” is a reserved path, not a claim it exists. Other paths are existing inputs/edits except the noted absent catalog below. Generated outputs belong to their schema owner only; regenerate only owned outputs. Required regression edits are assigned as narrow follow-ups after observed behavior, not invented per-leaf test mandates.

| ID | Class/seat | Depends | One behavior / exit | Exact write set |
|---|---|---|---|---|
| P01 | E/prime | — | Imported endpoint evidence | design/lan-mobile/p01-endpoint.md |
| P02 | E/senior | — | Imported fan-out evidence | design/lan-mobile/p02-state.md |
| P03 | E/senior | — | Imported recovery evidence | design/lan-mobile/p03-network.md |
| P04 | E/prime | — | Imported access evidence | design/lan-mobile/p04-access.md |
| P05 | E/prime | P01,P02,P03,P04 | Seal contract and ownership (this task) | contracts/catalog/lan-mobile.v1.md; design/lan-mobile/work-units.md; predecessor pointer files |
| B01a | C/senior | P05 | Endpoint-keyed selection; existing map type suffices | internal/conversation/selection.go; internal/seam/conversation_selection.go |
| B01b | C/senior | B01a | Explicit primary binding and ephemeral viewer windows | internal/seam/conversation_viewer.go (new); internal/conversation/viewer_window.go (new); internal/conversation/native_live_state.go; internal/conversation/window_state.go; internal/conversation/window_state_command.go |
| B01c | C/senior | P05 | Canonical attachment qualification/fence | internal/conversation/attachments.go; internal/conversation/attachment_qualification.go (new) |
| B01d | C/senior | B01c | Send admission uses exact coordinate; accepted work survives close | internal/conversation/journal_admission.go |
| B01e | C/senior | B01c | Hydration qualification | internal/conversation/journal_hydration.go |
| B01f | C/senior | B01c | Frames and acknowledgment qualification | internal/conversation/journal_frames.go |
| B01g | C/senior | B01c | Detach/resume ownership qualification | internal/conversation/catalog_mutations.go |
| B01h | C/senior | B01b,B01c | Window proof qualification (serial window edit) | internal/conversation/window_state_command.go |
| B02 | C/senior | P05 | Fan-out registry and bounded existing publisher | internal/bridge/state_fanout.go (new); internal/bridge/state_fanout_subscription.go (new); internal/bridge/state_push.go; internal/bridge/state_push_delivery.go |
| B03 | C/Luna | P05 | AssetHandler over supplied packaged fs.FS; MIME/missing/placeholder causes | internal/lanui/assets.go (new) |
| B04 | C/Luna | P05 | SocketPageChannel only, bounded pumps/envelopes | internal/lanui/page_channel.go (new); internal/lanui/page_channel_pumps.go (new) |
| B05 | C/Luna | B03,B04 | StartServer/Close, supplied handler; loopback literal validation | internal/lanui/server.go (new) |
| B06 | C/Luna | P05 | One-socket HostChannel and lifecycle | frontend/src/bridge/socketChannel.ts (new); frontend/src/bridge/hostChannel.ts (new) |
| B07 | C/Luna | B06 | Explicit transport selection, stable replacement and ready epoch | frontend/src/bridge/transport.ts |
| B08a | C/senior | B07 | One pending settlement path, observation hooks | frontend/src/bridge/pendingRequests.ts (new); frontend/src/bridge/client.ts; frontend/src/bridge/clientTypes.ts |
| B08b | C/senior | B08a | Unresolved identity bookmarks; pre-send capacity check (serial client edit) | frontend/src/bridge/requestBookmarks.ts (new); frontend/src/bridge/client.ts; frontend/src/bridge/clientTypes.ts |
| B09a | C/senior | B08b | Reconnect epoch/timer controller only | frontend/src/bridge/reconnectController.ts (new) |
| B09b | C/senior | B09a | Fresh attachment restore and visible-view refresh using existing reducers | frontend/src/shell/useHostConnection.ts (new); frontend/src/shell/useConversationJournal.ts; frontend/src/shell/useConversationControllers.ts; frontend/src/shell/conversationSelectionPersistence.ts |
| B09c | C/senior | B09b | Exact uncertain request reconciliation; no replay | frontend/src/bridge/reconcileRequests.ts (new) |
| B10 | C/Luna | B09c | ConnectionStatus renders controller only | frontend/src/shell/ConnectionStatus.tsx (new); frontend/src/shell/ConnectionStatus.css (new) |
| B11a | C/senior | P05 | Process-owner liveness distinct from viewer endpoint | internal/conversation/journal_interrupted.go |
| B11b | C/senior | P05 | ViewerLifetime leases at sync/async/refusal boundary | internal/bridge/viewer_lifetime.go (new); internal/bridge/request_admission.go; internal/bridge/envelope.go; internal/bridge/router.go; internal/bridge/router_deps.go |
| B11c | C/senior | B11b,B02 | Per-view Attach/subscription/ready/retire assembly, borrowed deps | internal/bridge/viewer_session.go (new); internal/bridge/startup_session.go; internal/bridge/router_deps.go |
| B12 | K/prime | B01a,B01b,B01c,B01d,B01e,B01f,B01g,B01h,B02,B05,B07,B09a,B09b,B09c,B10,B11a,B11b,B11c | First actual loopback packaged chat; compose host-owned binding/fan-out and lifetime | cmd/gormlin/lan_client_binding.go (new); cmd/gormlin/lan_loopback.go (new); internal/bridge/router_deps.go; internal/bridge/client_surface_policy.go (new); cmd/gormlin/window_normal_state.go; cmd/gormlin/window_startup.go; cmd/gormlin/window_normal_bridge.go; cmd/gormlin/state_sources.go; cmd/gormlin/window_normal_cleanup.go; cmd/gormlin/window_shutdown.go; internal/seam/client_capabilities.go (new); internal/hostwire/host_events.go; tools/wiregen/surfaces_lan.go (new); frontend/src/bridge/generated/hostEvents.gen.ts; frontend/src/bridge/generated/clientCapabilities.gen.ts (new); frontend/src/bridge/browserBootstrap.ts (new); frontend/src/main.tsx; frontend/src/App.tsx |
| M01 | C/Luna | B12 | mobilePane(saved:string,caps): four allowed panes, Browser->Chat | frontend/src/shell/mobilePanePolicy.ts (new) |
| M02 | C/Luna | B12 | useShellMode explicit forceCompact option, no desktop preference writes | frontend/src/shell/useShellMode.ts |
| M03 | C/Luna | B12 | Viewport/safe-area composer sizing helper/styles | frontend/src/shell/useMobileViewport.ts (new); frontend/src/shell/mobileViewport.css (new) |
| M04 | C/Luna | B12 | Touch sizing styles only | frontend/src/shell/mobileTouch.css (new) |
| M05 | C/Luna | B12 | Dialog mobile sizing and internal scroll styles only | frontend/src/shell/mobileDialogs.css (new) |
| M06 | C/Luna | B12 | Transcript min-width/overflow styles only | frontend/src/shell/mobileTranscript.css (new) |
| M07 | C/Luna | B12 | MobileConversationSwitcher receives existing catalog/select; retains controllers/drafts | frontend/src/shell/MobileConversationSwitcher.tsx (new); frontend/src/shell/mobileConversationSwitcher.css (new) |
| M08 | C/Luna | M01,M02,M03,M04,M05,M06,M07 | Register helpers/styles and gate Browser hooks/mounts, no leaf reimplementation | frontend/src/shell/Layout.tsx; frontend/src/shell/Stage.tsx; frontend/src/shell/StageTabBar.tsx; frontend/src/shell/useShellNavigation.ts; frontend/src/shell/useShellState.ts; frontend/src/browser/browserControl.ts; frontend/src/shell/useBrowserDriving.ts; frontend/src/shell/useStageRect.ts; frontend/src/shell/useShellZoom.ts; frontend/src/shell/useShellPointerClaim.ts |
| D01 | C/Luna | B12 | Canonical object/artifact HTTP read adapter; storage authority reused | internal/lanui/media.go (new); internal/lanui/artifacts.go (new) |
| D02 | C/Luna | B12 | WSS importer viewer lifetime cleanup, no multipart; no-change valid for proven existing portion | internal/imageimport/viewer_retire.go (new); internal/bridge/viewer_imports.go (new); internal/bridge/route_image_import.go |
| D03 | C/Luna | B12 | mediaURL pure delivery projection, native URI unchanged | frontend/src/bridge/mediaURL.ts (new) |
| D04 | C/Luna | D02 | Device picker invokes existing File import capture flow | frontend/src/shell/DeviceAttachmentPicker.tsx (new) |
| D05 | C/Luna | B12 | copyBrowserText(text):Promise result plus selectable fallback view | frontend/src/bridge/browserClipboard.ts (new); frontend/src/shell/ClipboardFallback.tsx (new) |
| D06 | C/Luna | B12 | openBrowserLink(url): result; http(s) browser facility, host path remains host | frontend/src/bridge/browserNavigation.ts (new) |
| D07 | C/Luna | B12 | nativeControls(caps) pure visibility selector | frontend/src/shell/nativeControlPolicy.ts (new) |
| D08 | C/prime | D01,D02,D03,D04,D05,D06,D07,M08 | Compose device adapters/media on loopback; serial shell join | cmd/gormlin/lan_loopback.go; cmd/gormlin/lan_client_binding.go; frontend/src/shell/Layout.tsx; frontend/src/shell/Titlebar.tsx; frontend/src/shell/useComposerImages.ts; frontend/src/shell/useVerifiedImage.ts; frontend/src/shell/transcriptToolResultParsing.ts; frontend/src/shell/ShellClipboardEffect.tsx; frontend/src/shell/useExternalOpenReveal.ts; frontend/src/shell/TranscriptFileChip.tsx |
| A01 | C/senior | D08 | Config definition/projection/validation, existing authority/catalog | internal/seam/lan_access.go (new); internal/seam/request_policy.go; internal/config/lan_access.go (new); internal/config/config.go; internal/config/control.go; internal/config/control_apply.go; internal/config/control_clone.go; internal/config/control_patch_count.go; internal/config/seed_file_fields.go; internal/config/file_overlay.go; contracts/catalog/config-field-catalog.v1.json; tools/wiregen/surfaces_lan.go; frontend/src/bridge/generated/config.gen.ts; frontend/src/bridge/generated/lanAccess.gen.ts (new) |
| A02 | C/Luna | A01 | CLI explicit seeds same authority, no live listener composition | cmd/gormlin/lan_flags.go (new); cmd/gormlin/main.go |
| A03 | C/senior | A01 | Sessions/cookie/revocation events and registry | internal/lanaccess/sessions.go (new); internal/lanaccess/session_cookie.go (new) |
| A04 | C/senior | A03 | Pairing challenge/exchange throttles using session registry | internal/lanaccess/pairing.go (new); internal/lanaccess/pair_limits.go (new) |
| A05 | C/senior | A03 | Authorize/CheckSession guard, host/origin/session rules | internal/lanaccess/guards.go (new) |
| A06 | C/senior | A04,A05,D08 | Protected routes and per-message enforcement, revocation socket wiring | internal/lanaccess/routes.go (new); internal/lanaccess/bridge_policy.go (new); internal/bridge/viewer_session.go |
| A07 | C/senior | A01,B05,A06 | Manager TLS/live listener lifecycle, borrowed route assembly | internal/lanaccess/manager.go (new); internal/lanaccess/listener.go (new) |
| A08 | C/Luna | A01 | LANStatus view read projection, no controls | frontend/src/admin/LANStatus.tsx (new) |
| A09 | C/Luna | A01 | LANSettings existing config command, full mobile management | frontend/src/admin/LANSettings.tsx (new) |
| A10 | C/Luna | A04 | LANPairing desktop-only deliberate code display/renew | frontend/src/admin/LANPairing.tsx (new) |
| A11 | C/Luna | A03 | LANSessions revoke/read and logout result projection | frontend/src/admin/LANSessions.tsx (new) |
| A12 | C/Luna | A08,A09,A10,A11 | Register Admin controls and shared LAN access bridge client | frontend/src/admin/GeneralPanel.tsx; frontend/src/admin/LANAccessPanel.tsx (new); frontend/src/bridge/lanAccessClient.ts (new) |
| A14 | C/Luna | A04 | Unauthenticated LANPairingForm exchange/error/expired/rate-limit flow; no data reads | frontend/src/shell/LANPairingForm.tsx (new); frontend/src/bridge/lanPairing.ts (new) |
| A13 | K/prime | A02,A06,A07,A12,A14,M08,D08 | Actual config/control routing and TLS LAN phone/tablet chat/image witness | cmd/gormlin/lan_access.go (new); cmd/gormlin/lan_client_binding.go; cmd/gormlin/window_normal_state.go; cmd/gormlin/window_normal_bridge.go; cmd/gormlin/window_normal_cleanup.go; internal/bridge/route_lan_access.go (new); internal/bridge/router_routes.go; internal/bridge/router_deps.go; frontend/src/bridge/browserBootstrap.ts; frontend/src/App.tsx |
| V01 | K/senior | A13 | Sleep/background streaming, reconnect/draft/uncertain send without duplicate; desktop live | design/lan-mobile/evidence/v01.md (new); no product edits |
| V02 | K/senior | V01 | Two-client isolation, same-head authority arbitration, exact cancel; unrelated conversation live | design/lan-mobile/evidence/v02.md (new); no product edits |
| V03 | K/UI | V02 | Real iPhone keyboard/orientation/nav/dialog/overflow/attachment, saved Browser->Chat; desktop Browser available | design/lan-mobile/evidence/v03.md (new); no product edits |
| V04 | K/UI | V03 | Real iPad same workflow, narrow multitasking when available, single pane | design/lan-mobile/evidence/v04.md (new); no product edits |
| V05 | K/senior | V04 | Pairing/session denial/expiry/revocation incl open socket/media/import; desktop work survives | design/lan-mobile/evidence/v05.md (new); no product edits |
| V06 | K/senior | V05 | Wrong Host/Origin, malformed/oversize, slow viewer; sibling progress | design/lan-mobile/evidence/v06.md (new); no product edits |
| V07 | K/senior | V06 | Taken port/bad certificate/enable-disable/recovery, Admin actual status; accepted work survives | design/lan-mobile/evidence/v07.md (new); no product edits |
| V08 | K/prime | V07 | Join reviewed corrections and final packaged replay chat/media/reconnect/revoke on both devices | design/lan-mobile/evidence/v08.md (new); no product edits |
| V09 | E/independent senior | V08 | E review production seams and actual evidence; findings only, missing device proof remains missing | design/lan-mobile/evidence/v09.md (new); no product edits |

## Shared ownership and submissions

All dependencies are cumulative; a consumer imports exact named predecessor commits, not textual reports. Verify ancestor relationship and import only missing commits in listed dependency order, parents before children. Prime assembles/reviews the checkpoint and records its actual SHA before starting the next submission. Stage boundaries are assembled bases, not a 32-task limit. No automatic landing on the running checkout.

Browser tier ends at B12. Mobile/device tier starts from B12; D08 depends on M08 to serialize Layout and hook composition. Access starts from D08; A13 is the next runtime join. V01–V09 sequentially reserve device/runtime mutation; review cannot manufacture evidence. B12/A13/V08 may join/replay; discovered feature defects return to their leaf owner with an exact correction write-set, not broad implementation inside a witness.

Serial overlaps: B01b->B01h window_state_command; B08a->B08b client/clientTypes; B11b->B11c->B12->A13 router_deps; B11c->A06 viewer_session; B12->M08->D08 shell composition; B12->D08->A13 cmd binding; B12->A01 wire registry; A02 main CLI is separate from A13 listener join. B12 is initial shared cmd owner, D08 then A13 only in subsequent assembled tiers. M08 owns Browser/native hook registration; D07 is policy only and D08 applies it without reimplementing M08.

P05 supplies contracts, not missing platform code. B11c introduces NewViewerSession(ch seam.PageChannel, deps Deps, ready hostwire.HostReady, fanout *StateFanout) (*ViewerSession,error), Start() error and Retire(context.Context) error; host binding owns endpoint close, session owns router/subscription only. Deps.ViewerLifetime hooks are installed by B11b; B11c only adds fan-out field and startup subscription. B12 supplies immutable endpoint deps and host incarnation/capabilities, owns ready-before-traffic ordering and complete cleanup retries.

Mobile leaf components accept props/callbacks from existing owners: switcher catalog/selected/onSelect; picker capture/onFiles; status connection snapshot; Admin state/client/onRefresh. They do not instantiate their own HostClient, authority store, transport or state machine. M08 imports CSS once under a LAN surface marker, gates hooks through explicit enabled/capability inputs (no conditional React hook invocation), and normalizes saved navigation before any Browser mount.

A01 owns config schema and wire generation; A03–A07 implement one lanaccess package behind those types. Manager delegates to session/pair/guard modules rather than duplicate state. A13 registers LAN bridge schemas and exposes controls through existing Admin channel. No A leaf touches main composition besides A02's explicit CLI seed hook. Pair command enforces native display at authority ingress while paired mobile config/revoke is allowed.

## Evidence required and prime prerequisites

Each C receipt: commit, exact changed paths, observed source/build/type checks and actual unresolved cause; no live-capability claim. Existing correct behavior/no change is valid. Each K receipt: actual production caller, composition path, authority/far-side observation, refreshed operator state, induced failure, surviving sibling, exact packaged tree/process/device and correlated diagnostics. For B12 use existing real provider turn plus desktop observer; A13 uses authenticated physical devices and object identity/import result. No TDD or mock suite substitutes for those observations.

Factual prerequisites: physical iPhone/iPad and device trust/reachable TLS origin are unobserved. Prime selects provisioned cert/key/hostname and coordinates access before A13; no custom CA product. Existing dispatch/frame books are process-local, so reconnect after restart may leave exact outcome unknown; this is disclosed, not a replay license. Asset bundle in source is a placeholder until actual packaging; B12 must package real assets. Existing ignored config-field-catalog.v1.json is not present in this isolated base: A01 must read the current canonical main-checkout catalog read-only and import a reviewed exact catalog snapshot into its isolated branch before amendment; never fabricate replacement catalog or edit main. The main-checkout catalog's existence was verified read-only during P05. Other absent contract references must be provided at committed SHA or operative excerpts.

All model/role routes must be resolved live by prime before dispatch. The skill's old 32-task statement conflicts with the observed 80f1d410 source-cap removal; use current source/runtime admission, not the obsolete count. No next submission or implementation launched by P05. Jeff acceptance, merge, deployment and public release remain distinct; public release is not authorized.
