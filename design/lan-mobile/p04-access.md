# P04 — LAN access and setup contract

Work class E: proposed integration contract, not implementation or a runtime witness. Next consumer: **P05**, which reconciles this fragment with P01–P03 and assigns the A/D construction seams below. Only this file is owned by P04.

## Observed baseline and evidence

Observed worktree HEAD: `80f1d4108a5d3b16de401b805d6bcd7cd4c57d62`; supplied base `364948d140d5b30ecf51db25660a9a3c083fc780` is its ancestor. Initial `git status --short` was empty. HEAD adds the Jobs/research task-size change; no source was changed here. `CLAUDE.md` and `design/lan-mobile` were absent in this worktree; repository rules and current catalog contracts were read, read-only, from `C:/Users/jeffr/projects/gormlin`. These ignored documents must be carried inline into construction briefs, not assumed present in child worktrees.

Source observations (symbol anchors are intentional; proposed symbols below are not claims of existing implementation):

| Source | Existing seam / implication |
| --- | --- |
| `internal/config/control.go`: `Authority.ReadConfig`, `ApplyConfig`, `completeApply` | One config authority; commit receipt includes consumer errors. Saving desired settings does not establish a listening socket. |
| `internal/seam/request_policy.go`: `ConfigView`, `ConfigPatch`, `ConfigApplyCommand`, `ConfigApplyReceipt` | Existing read/apply wire, command identity, expected revision and host-stamped source/endpoint. |
| `internal/config/consumers.go`: `SubscribeConsumer`; `cmd/gormlin/toolface_config.go`: `toolFaceRebinder` | Existing local consumer pattern, unsubscribe lifetime and nonblocking effect error. Consumer callbacks must not synchronously call Read/ApplyConfig. |
| `cmd/gormlin/main.go`, `toolface_flags.go` | Explicit flags, validation before bind, operator-visible selected/bound addresses. LAN is a distinct listener, not a wider Palace tool face. |
| `frontend/src/admin/GeneralPanel.tsx`; `frontend/src/bridge/configClient.ts`: `applyConfig` | Existing Admin configuration and refresh path; extend it, do not build another settings backend. |
| `internal/assets/embed.go`: `Bundle()` | Existing embedded packaged frontend `fs.FS`; serve this same bundle. |
| `internal/seam/page_channel.go`: `PageChannel`; `internal/bridge/router.go`: `Attach`; `router_deps.go`: `Deps` | Transport boundary is already separable from shared Go authorities. |
| `internal/hostwire/host_events.go`: `HostReady` | Has endpoint, attachment and `image_import_available`, but no general client presentation capability record in the inspected struct. |
| `cmd/gormlin/window_normal_bridge.go`: `normalComposition.bridgeDeps` | Native window, Browser, stage rectangle, zoom, picker and clipboard callbacks are installed explicitly. Do not copy these callbacks into a LAN client. |
| `internal/bridge/route_config.go`: `configRequest` | Stamps source `admin`; this string alone cannot distinguish local desktop from authenticated LAN Admin. |
| `internal/bridge/route_image_import.go`: `routeImageImport` | Existing import owner includes endpoint, conversation, attachment/revision and page token; validates attachment before publishing. Reuse this route. |
| `internal/browser/cef/external_resources.go`: `ConfigureShellResources`, `externalResource`; `frontend/src/shell/useVerifiedImage.ts`; `transcriptToolResultParsing.ts` | Desktop object/artifact URLs are CEF shell-context resources, not a LAN HTTP service. LAN needs authenticated URL adaptation, not exposure of the object directory. |
| `cmd/gormlin/window_normal_runtime.go`: `normalComposition.runtime` | Message authority, image importer and object store are composed once. LAN clients share these owners. |

Read current contracts: `contracts/catalog/config-live-apply.v1.md` (including later amendments), `shell-cef-migration.v1.md`, `native-file-pick.v1.md`, `composer-images.v1.md`, and `wire-contract.v1.md`. Preserve existing stale-config rebase/later-Save-wins behavior; do not introduce a new stale-revision rejection. Preserve CEF's privileged shell main-frame/origin check and Browser separation. Existing contracts contain historical implementation-status language; source observations above, not that language, establish this baseline.

## Product and setup decision

One optional HTTPS listener in the existing packaged Go process serves the existing React bundle and authenticated WSS PageChannel. No second frontend, conversation API, authority, persistent session database, proxy requirement, CA manager, or automatic network/trust configuration.

Defaults: disabled; listen proposal `0.0.0.0:8443`; no configured public origin or certificate paths. Nothing binds until explicitly enabled with a complete valid configuration. One origin per listener; IPv4 private address or operator-managed DNS name in the URL is acceptable. An explicit IPv6 listen address is supported; no implicit dual-stack promise. Do not silently choose a different port or scan interfaces.

Operator setup in desktop Admin > General > LAN access:

1. Supply listen address, canonical HTTPS origin, PEM certificate-chain path and PEM private-key path. Certificate/private key are provisioned outside Gormlin using standard certificate tooling. The certificate must cover the origin hostname/IP and be trusted by the device. Never suggest bypassing certificate validation.
2. Save the selection. Show desired settings and actual listener state separately, with the specific remedy for a bind/certificate failure. Show the actual origin only once serving. Provide Pair device and connected-session revoke controls.
3. Open that origin on iPhone/iPad, establish device trust externally if necessary, then enter the one-use code shown on desktop. The packaged app's unauthenticated view is a small pairing form; no backend data is loaded until authenticated.

A real iPhone/iPad, reachable LAN address/firewall allowance and device certificate trust remain explicit witness prerequisites. This task neither provisions nor changes any of them. Do not infer reachability/trust from a successful host bind.

## Config schema, wire and ownership (A construction seam)

New canonical types in `internal/seam/lan_access.go`:

```go
type LANAccessConfig struct {
    Enabled bool `json:"enabled"`
    Listen string `json:"listen"`
    Origin string `json:"origin"`
    TLSCertFile string `json:"tls_cert_file"`
    TLSKeyFile string `json:"tls_key_file"`
}
```

Add `Config.LANAccess` in `internal/config/config.go` with JSON key `lan_access`, `ConfigView.LANAccess LANAccessConfig`, and `ConfigPatch.LANAccess *LANAccessConfig` in `internal/seam/request_policy.go`. A non-nil patch replaces this complete selection; nil leaves it unchanged. Missing stored section decodes to disabled defaults. Disabled selection may have empty paths/origin; retain populated values for later reuse. Disabled must remain repairable even if an old certificate path is now broken.

Use existing `gormlin.config.read.v1` / `gormlin.config.apply.v1` and `ConfigApplyReceipt`; no duplicate apply endpoint. Extend config clone, patch-count, validation/application, decode/file projection and generated wire registration. Proposed helpers in `internal/config/lan_access.go`: `DefaultLANAccessConfig()`, `ValidateLANAccessConfig(seam.LANAccessConfig) error`, `applyLANAccessPatch(Config, seam.LANAccessConfig) (Config, error)`. Carry the field through config file catalog/generation (`contracts/catalog/config-field-catalog.v1.json`) rather than ignoring watched-file changes.

Validation: nonempty IP-literal listen host with explicit port 1–65535; no ephemeral port default. Origin is exactly one normalized `https://host[:port]`, no credentials/path/query/fragment/wildcards; normalize omitted 443 once. Origin port must equal listen port (no reverse proxy in v1). Certificate/key paths must be absolute when enabled. Read/parse the pair before replacing an active listener; check key match, validity interval and certificate hostname against origin. Certificate expiry is visible in status. Never load PEM content into config view, logs or frontend. No client certificate requirement. TLS minimum 1.2; no plaintext HTTP listener or downgrade fallback.

Proposed launch functions in `cmd/gormlin/lan_flags.go`: `registerLANFlags(*flag.FlagSet, *cliFlags)` and `validateLANFlags(cliFlags) error`. Flags: `--lan-enabled=<true|false>`, `--lan-listen=<ip:port>`, `--lan-origin=<https-origin>`, `--lan-tls-cert=<absolute-path>`, `--lan-tls-key=<absolute-path>`. Track explicitly visited flags so defaults never overwrite stored choices. Merge only explicit flags through the same initial config authority once; later live saves win. Invalid explicit selection prints actionable usage before any LAN bind. Do not add a second service executable or headless mode in this unit. Pairing/session secrets never appear in CLI arguments.

One host-lifetime `lanaccess.Manager` owns listener, TLS material, challenge, session map, and connection revocation subscriptions. Proposed files: `internal/lanaccess/manager.go`, `listener.go`, `sessions.go`, `guards.go`; composition in `cmd/gormlin/lan_access.go`. It borrows `assets.Bundle()`, the normal shared backend, and the transport factory defined by P01/P05; it does not own their shutdown.

Proposed manager integration methods:

```go
Apply(ctx context.Context, desired seam.LANAccessConfig, revision uint64) error
State() seam.LANAccessState
Close(ctx context.Context) error
BeginPairing(ctx context.Context, commandID seam.OpaqueID) (seam.LANPairingChallenge, error)
RevokeSession(ctx context.Context, commandID, sessionID seam.OpaqueID) error
```

`LANAccessState` contains desired revision, active revision, listener generation, state (`disabled`, `starting`, `serving`, `failed`), actual bound address, active origin, certificate expiry, pending desired effect, safe error code/cause, and session summaries (non-secret ID, label, created/expires times). A failed desired change may retain an old serving listener: report `serving` with old active revision/origin plus pending effect and error, never claim the new configuration is serving. No configured listener is an ordinary disabled state.

Register one `SubscribeConsumer("lan-access", ...)`, using the existing named nonblocking consumer-error pattern to keep Chat and corrective Admin saves live. Rebind is bounded and serialized; no network probes or shutdown waits under config authority locks. Preflight TLS first. For different addresses, prepare the new listener before swapping admission; for the same address, quiesce only LAN, close old socket, bind replacement, and attempt restoration on bind failure. Report both failures if restoration fails. Explicit disable always closes admissions/connections and revokes challenges/sessions, even if loading a configured cert would fail. Successful replacement increments listener generation and invalidates old sessions; unsuccessful preflight retains the old generation. Same-value Save explicitly retries a failed desired effect. Certificate replacement at the same paths is loaded by explicit Save/restart, not a new file watcher. Host shutdown unsubscribes, closes connections/listener, joins owner work, then releases shared owners through existing shutdown.

## Pairing and revocation control (A/D seam)

New `seam.LANAccessControl` in `internal/seam/lan_access.go`: `ReadLANAccess(context.Context) (LANAccessState, error)` and `CommandLANAccess(context.Context, LANAccessCommand) (LANAccessReply, error)`. Command fields: `command_id`, `action` (`pair`, `revoke`, `revoke_all`), `session_id` only for revoke. Endpoint/trust is host-stamped, never supplied by JSON. Add `Deps.LANAccess`; route in `internal/bridge/route_lan_access.go` using `SchemaLANAccessRead = "gormlin.lan.access.read.v1"` and `SchemaLANAccessCommand = "gormlin.lan.access.command.v1"`, normal correlated reply/error conventions. Generate TypeScript from these types. Exact command retry must not mint a second challenge or repeat a differently targeted revoke; retain bounded command results in manager memory for their live challenge/session lifetime.

Desktop-only local access setup controls are a reversible v1 policy choice: LAN clients may read safe access status and log themselves out, but cannot change `patch.lan_access`, mint codes, or revoke other devices. Enforce at host ingress using a trusted transport classification, not `Source == "admin"`, endpoint text prefix, user-agent, screen size, or client capability claim. This does not remove mobile Admin or its other existing operations. Local CLI/file edits remain configuration-authority inputs; agent operations retain existing permission rules. P05 must pass the trusted local/remote distinction to config and access control rather than globally changing all Admin sources.

Challenge: one active code, 10 characters of unambiguous uppercase base32 from `crypto/rand`, expires after 120 seconds, at most five failed submissions before invalidation. New Pair replaces the old challenge. Store only a digest for validation; code is shown once in the requesting desktop surface, never broadcast in HostReady/state pushes, retained command logs, transcripts or diagnostics. A same-command response may keep the code only in bounded live secret memory until expiry/consumption. This narrow local-only pairing response is an explicit exception to PageChannel's no-credential-material wording; provider credentials and session cookie values still never enter PageChannel. P05 must carry that exception with the wire entry so construction does not inadvertently log the response body.

HTTP exchange: `POST /lan/pair`, JSON `{code, label?}` (4 KiB maximum; label at most 80 printable characters, display metadata only). Require same-origin guard below, JSON content type and `X-Gormlin-LAN: 1`. Five-attempt challenge cap plus bounded per-peer and global throttling (10/minute per peer, 60/minute global) return 429 with Retry-After; peer is socket address, never forwarded headers. Successful atomic consume creates 32 random bytes of opaque session token; store its digest and non-secret session ID, creation/absolute expiry, listener generation. Maximum 16 active sessions; refuse visibly rather than evict an existing device. Response has only non-secret expiry/status. Cookie: `__Host-gormlin_lan`, `Path=/; HttpOnly; Secure; SameSite=Strict`, no Domain, Max-Age 28800 (8 hours absolute, no silent renewal). No URL/query token, JWT, localStorage credential or persistent auth store. Process restart requires re-pairing; Admin states this plainly.

`POST /lan/logout` uses the same origin/header/session guard; revoke caller's session and expire cookie. Desktop revoke/revoke_all immediately prevent new reads/commands, close matching WSS connections (1008), and discard unsent queued deliveries. Expiry does the same. Do not cancel an already accepted message, job, or provider operation. Cookie deletion alone is not revocation: server digest removal/generation invalidation is authority. HTTP response loss after successful pairing means user may need a new code; do not replay a consumed code to mint another session.

## Common guards and transport interfaces (A integration seam)

Proposed `internal/lanaccess/guards.go` public boundary:

```go
type RequestClass uint8 // Pair, SessionMutation, Upgrade, Media, Static
// Identity contains only server-owned IDs/generation/expiry; never raw token.
type Identity struct { SessionID seam.OpaqueID; ListenerGeneration uint64; ExpiresAt time.Time }
func (m *Manager) Authorize(r *http.Request, class RequestClass) (Identity, error)
func (m *Manager) CheckSession(id Identity) error
func (m *Manager) OnRevoked(sessionID seam.OpaqueID, close func()) (unsubscribe func())
```

All HTTP routes first require TLS and exact canonical Host/port match to configured active origin. Do not trust X-Forwarded-Host/Proto or expose a proxy mode. Reject malformed/duplicate host, cross-origin or `Origin: null`. Pair/session mutations and WSS upgrade require an exact Origin header; absent Origin is refused. Do not emit permissive CORS headers. Static GET/HEAD may omit Origin and require no session but serve only packaged public assets and pairing/app shell; they expose no config, catalog, diagnostics, directory listing, or dynamic data.

Authenticated media GET/HEAD requires live cookie/session and host/TLS guards. If Origin exists it must match. For ordinary image/download requests without Origin, accept only exact-origin Referer or `Sec-Fetch-Site: same-origin`; refuse absent provenance rather than accepting cross-site embedding. Use `Referrer-Policy: same-origin` on app documents so mobile media gets a usable same-origin fallback. Reject `cross-site`/`same-site` fetch metadata even with a cookie. Range and download requests run the same guard. No digest/path knowledge substitutes for authentication. Set private dynamic responses `Cache-Control: no-store`, `X-Content-Type-Options: nosniff`; no service-worker/offline transcript cache in v1. HTML/active document uploads must download as attachments rather than execute on app origin.

Proposed WSS route `/lan/bridge`: authenticate before upgrade, then mint an independent endpoint and attach the existing bridge with shared Go authorities. Call `CheckSession` at inbound command admission and outbound private-data delivery, not only at handshake; subscribe to revocation/expiry and recheck after subscription to close the race. Frames must remain existing bridge envelope/schema shapes. Use bounded connection queues and existing envelope/import limits; a slow or broken device disconnects that client, not shared execution. Cap four live sockets/session, 32/listener. An auth failure before upgrade is HTTP 401/403; after upgrade it closes 1008 with a non-secret reason. Do not retry/redispatch uncertain writes automatically.

Upload is **existing `gormlin.image.import.v1` over authenticated WSS**, not a new multipart API. Every begin/chunk/commit/status/abort passes current session admission. Retain endpoint/attachment/page-token owner checks and importer limits. Losing the socket releases the client attachment/import lifetime according to P01/P02; already accepted operations keep the host-lifetime context and their durable receipts. A reconnect creates a fresh client endpoint and reloads canonical state; it never attaches to another device's page token or assumes a timed-out send failed.

Media adapters may mount `/lan/objects/sha256/{aa}/{bb}/{digest}` and `/lan/artifacts/{owner}/{name}` only with `Authorize(..., Media)`, existing strict URI/path validation, bounded reads and canonical root containment (including symlinks). Object digest/content verification and media MIME handling stay shared with existing behavior. Never use a general FileServer over artifacts, objects, data root or workspace. D uses a central transport-aware URL resolver for all previews/downloads, retaining `gormlin-objects://` in durable content. HTTP URLs are delivery projections only. P02/P05 owns exact media handler extraction and attachment lifecycle; these guards are mandatory wherever those handlers land.

Failures use existing typed bridge error envelopes and a compact HTTP `{error:{code,message}}` for handshake/pair/media failures. Proposed cause vocabulary: `lan_disabled`, `lan_tls_invalid`, `lan_bind_failed`, `lan_origin_mismatch`, `lan_pair_invalid`, `lan_pair_expired`, `lan_rate_limited`, `lan_session_expired`, `lan_session_revoked`, `lan_capacity`, `lan_local_only`, `lan_capability_unavailable`. Map auth missing/expired/revoked to 401, host/origin/local-only to 403, malformed input to 400, size to 413, capacity/rate to 429, unavailable listener/backend to 503 where an HTTP responder exists. Preserve internal causal error and safe operator remedy; never serialize token/code/key/PEM or arbitrary submitted bodies into error logs.

## Client capabilities and mobile UI (D construction seam)

New canonical `seam.ClientCapabilities` in `internal/seam/client_capabilities.go`, carried as required `HostReady.ClientCapabilities` in `internal/hostwire/host_events.go`, generated to frontend types:

```text
surface: "desktop" | "lan"
panes: ["chat", "board", "jobs", "admin"]       # LAN exact set
browser: false
native_window_controls: false
native_file_pick: false
native_clipboard: false
native_zoom: false
lan_access_manage: false
image_import: true                             # only when actual importer wired
```

Desktop explicitly reports its actual installed capabilities and includes Browser; do not change desktop navigation/Browser or agent browser tool availability. Keep `image_import_available` coherent during migration. Capabilities come from transport composition, never from user-agent detection. Until LAN HostReady arrives, render pairing/connecting state, not a desktop-default shell. Missing capabilities on a LAN connection fail closed; desktop compatibility remains scoped to verified native transport.

New `frontend/src/admin/LANAccessPanel.tsx` and `frontend/src/bridge/lanAccessClient.ts` consume the above config/read/command interfaces. Reuse GeneralPanel and existing config refresh/error conventions. Pair code remains component-local ephemeral state and disappears on consumption/expiry/unmount. No status log or toast includes it. Mobile shows access status and Sign out; setup/manage controls explain that desktop controls them.

D's shared capability selector must gate navigation **and mounting**. LAN/mobile offers exactly Chat/Board/Jobs/Admin, a single pane, independent client navigation; saved Browser selection normalizes to Chat before rendering. Never mount Browser stage, run its layout effects, send Browser geometry, or install native titlebar/window handlers on LAN. Gate native picker/clipboard/zoom controls as well; browser-native file selection uses the existing import route. Host dispatch must independently refuse excluded presentation schemas even if a crafted frame bypasses React. Build an explicit admitted schema/action map for the mobile surfaces rather than assuming a `gormlin.browser.*` prefix covers every native route. Do not remove provider/native enrollment tools merely because they contain the word native; gate actual local-window/picker effects, preserve shared backend operations. Agent browser tools remain bound to their existing tool authority.

Exact hook for transport integration: propose `bridge.Deps.ClientCapabilities` and a host-only `ClientTransportKind` (`native`, `lan`), checked before schema routing and forwarded to config/access local-only checks. A field in untrusted frame payload cannot override either. P05 may align names with P01's transport endpoint metadata, but must keep one canonical definition and these semantics. Mobile session IDs and endpoint IDs are distinct: one device cookie can own multiple independent tabs/endpoints; shared principal/backend does not imply shared navigation.

## Observability and later acceptance evidence

On the exact route, log listener prepare/bind/swap/disable/failure, config desired/active revisions, generation, pairing issued/consumed/expired (never value), session created/revoked/expired, host/origin refusal, upgrade admission, disconnect and capability refusal. Carry operation/correlation IDs through bridge work and non-secret session/endpoint IDs in diagnostics; bounded metric labels only. Logs preserve actual causes, including close/rebind failures. Admin shows concise human status/remedy, not the audit transcript.

Later capability witness, not performed here: packaged desktop Save -> real TLS listener -> trusted iPhone and iPad pairing -> same packaged UI and shared conversations with independent navigation; read/upload media; start an operation and disconnect mobile; observe its retained completion from desktop/reconnected client. Exercise wrong origin, absent/expired cookie, used code, revoked live WSS, invalid cert/bind collision, and stale saved Browser navigation. Each refusal must leave desktop Chat and agent Browser operations alive. Record real device trust/reachability prerequisites and the build/process/receipt; a build or isolated guard test is not this witness. Capture targeted regression checks only after observing the assembled behavior.

## P05 reconciliation / unresolved evidence

All new symbols/routes above are proposals; no LAN listener, TLS handshake, device trust, WSS, pairing or mobile rendering was exercised. No server was started. Existing source supports reuse but does not prove multi-client liveness. P05 must reconcile P01 transport lifecycle, P02 media adapters and P03 shell navigation with these names, include host-stamped transport classification in every path, and assign shared schema/generated/config-catalog changes to one construction owner. If catalog contracts are ignored in a construction worktree, include their relevant amended clauses inline. No human ruling is needed for the reversible defaults chosen here; device trust/access may still block the eventual witness.
