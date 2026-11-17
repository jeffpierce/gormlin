# LAN mobile v1 — integrated construction contract

Status: E, sealed for construction; no runtime/device claim. Scope authorized by Jeff 2026-11-16 18:35 PST. P05 recovery integration at base 80f1d4108a5d3b16de401b805d6bcd7cd4c57d62 (parent 364948d140d5b30ecf51db25660a9a3c083fc780).
Imported, in order, exact commits P01 194640f30a4cf04977b5f3834de4df7e0583c281, P02 59baeb50f709a0cd161613d5827482166ca625de, P03 30ae3628c02b67de26da46fadc02d871b063389e, P04 3e9b73b5b04201f966bf6d6d9304b375efdbc3ef. All four parent the observed base. Their original texts remain historical evidence in Git; this document is the sole operative LAN contract. Ownership/dependencies: [work units](../../design/lan-mobile/work-units.md).

## Scope and reconciliations

Reuse assets.Bundle(), existing React application, Go authorities, schemas, transcript reducers, object store and image importer. No second API taxonomy/store/frontend. LAN optional, disabled by default. Phone and tablet always single pane: Chat/Board/Jobs/Admin only. Saved Browser selection becomes Chat before rendering; Browser components, layout effects and pane controls never mount. Desktop Browser and agent tools remain intact.

P02 is state fan-out; P03 is network readiness/recovery. P04's references assigning media to P02 or navigation to P03 were incorrect. Media belongs to D rows; presentation to M rows. D02 reuses image import over WSS, not HTTP multipart. B05 loopback HTTP is a development witness only, bound to literal loopback with exact Host/Origin validation; it never widens into LAN plaintext. A07 supplies TLS-only LAN.

Full mobile Admin remains in scope, including LAN settings and session revocation. P04's blanket local-only management proposal is NOT adopted. Initial pairing code display remains desktop-only as specified by the authorized plan: an unpaired device cannot authorize itself, and codes are not broadcast. Paired mobile can read status/config, apply settings, revoke sessions and sign out. UI warns that disabling/reconfiguring/revoking itself can sever its connection; a lost reply remains uncertain, not optimistic success. This restriction on code display does not prohibit mobile Admin or unrelated provider/enrollment/host-workspace operations.

## Observed source anchors

These are source observations, not live proofs. Read main CLAUDE.md read-only where absent in worktree. Existing conversation-workflow.v1.md's independent execution/attachment rules apply; its older SQLite/frame persistence description is not claimed here.

| Source symbol/path | Evidence / required change |
|---|---|
| cmd/gormlin/window_normal_bridge.go bridgeDeps | Deps.Endpoint points at desktop surface; copy must replace it. |
| internal/conversation/selection.go; native_live_state.go | Selection map currently keyed by principal; endpoints alone do not isolate navigation. |
| internal/conversation/window_state.go; window_state_command.go | Singleton durable primary window; route by explicit endpoint binding. |
| internal/conversation/attachments.go ValidateAttachment | ID lookup alone; qualify full supplied coordinate at authority boundary. |
| internal/conversation/journal_interrupted.go interruptedOwner | Endpoint inequality currently means host stopped. Compare registered process identity, preserve uncertainty. |
| internal/conversation/orphan_process.go RegisterEndpointProcess/endpointProcess | Existing process records live for host lifetime; reuse. |
| internal/bridge/request_admission.go SubmitRequest/guardJob | Async callback outlives synchronous route; retirement lease must extend through callback/refusal/cancel-before-start. |
| internal/bridge/startup_session.go Publish; cmd/gormlin/state_sources.go | Per-publish setters replace state sink; config Subscribe removal currently discarded. One host registration owner required. |
| internal/bridge/state_push.go; state_push_delivery.go | Existing per-router coalescing/retry; bound pending plus in-flight keys. |
| internal/bridge/route_image_import.go | Already stamps endpoint into upload owner, validates coordinates, supports begin/chunk/commit/status/abort. |
| internal/imageimport/lifecycle.go expire | Existing bounded import expiry/cancel/data release; preserve and add exact viewer cleanup only where necessary. |
| frontend/src/shell/useComposerImages.ts | Existing File upload/chunk flow, limits and capture proof; reuse. |
| frontend/src/shell/useShellMode.ts; Layout.tsx; Stage.tsx | Responsive compact exists, initial split/default Browser hooks require explicit capability gating. |
| frontend/src/shell/conversationControllerState.ts | Draft belongs to controller. Keep controllers through navigation/reconnect. |
| internal/assets/embed.go Bundle | Packaged fs.FS; placeholder is not a usable production bundle. |
| internal/conversation/journal_book.go; frame_store.go; transcript_seam.go | Process-local dispatch/frame books; transcript generation/receipt fields cannot establish every historical outcome. |

## Identity, admission and retirement

One page connection = fresh host-minted SurfaceEndpoint, shared operator principal, independent attachments and navigation. Cookie/session != endpoint. Register actual OS process before accepting work. Do not SetCurrentEndpoint per viewer. Reconnection creates a fresh endpoint; restore that tab's desired navigation by existing resume calls, never copy desktop selection or old attachment proof.

Proposed seam port:
```go
type ConversationViewerStore interface {
 BindViewerConversationWindow(context.Context, SurfaceEndpoint) (WindowConversationState, error)
}
```
Conversation Store owns ephemeral viewer windows keyed by endpoint; BindPrimaryConversationWindow explicitly binds the durable desktop slot. Unknown/closing/closed endpoints refuse CodeAttachmentStale, never fall through to desktop. Selection/revisions keyed by endpoint. Resume is navigation; New/Promote/standing-route changes remain shared mutations. Viewer close removes ephemeral window/selection only after attachment closure succeeds.

ValidateAttachment keeps existing signature; require registered matching full endpoint, attachment endpoint/conversation/revision/open state, under admission fences. Legacy ID-only detach validates its host-stamped endpoint/conversation/open state without adding fictitious revision fields. Qualify send admission, hydrate, frames/ack, detach and claimed window proof. Accepted operation execution must not revalidate a now-closed viewer attachment.

```go
// bridge
type ViewerLifetime struct { /* fence, reference counts, drained signal */ }
func NewViewerLifetime() *ViewerLifetime
func (*ViewerLifetime) Enter() (finish func(), err error)
func (*ViewerLifetime) Retire(context.Context) error
// cmd/gormlin, composition only
func (*normalComposition) openLANClientBinding(context.Context) (*lanClientBinding, error)
func (*lanClientBinding) Endpoint() seam.SurfaceEndpoint
func (*lanClientBinding) Deps() bridge.Deps
func (*lanClientBinding) Retire(context.Context) error
```
Add Deps.ViewerLifetime. Lease entry before routing; async submissions retain a child lease until callback completion, refusal or canceled-before-start cleanup. A synchronous router defer alone is insufficient. Fence prevents new ingress; Retire waits callbacks, not provider/jobs. Socket loss stops subscription, closes socket to unblock writes, joins delivery, drains leases, aborts only unfinished viewer uploads, closes exact endpoint. Never call shared Lanes.Retire/Authority.Close/Stop on viewer loss. Failed retirement remains fenced and retained in host-owned retry cleanup; partial-open cleanup uses independent bounded context and preserves both errors.

Fix interruptedOwner: policy-claimed executor precedence remains; compare origin/current registered HostProcessIdentity, then consult IsOperationActive for same-process origins, even closed viewers. Missing/failed evidence remains reconciliation uncertainty. Keep process provenance for accepted operations. Accepted messages/providers/tools/jobs/policy waits survive viewer loss; explicit Stop and actual host shutdown remain distinct.

## State fan-out

```go
type StateSubscriptionOptions struct { PendingLimit int }
const StateMobilePendingLimit = 4096
func NewStateFanout(*slog.Logger) *StateFanout
func (*StateFanout) BindSources([]StateSource) error
func (*StateFanout) Changed(seam.StateTopic, string, int64)
func (*StateFanout) TryChanged(seam.StateTopic, string, int64) bool
func (*StateFanout) Subscribe(*Router, StateSubscriptionOptions) (*StateSubscription, error)
func (*StateFanout) Close()
func (*StateSubscription) Stop()
func (*StateSubscription) Close()
func (*StateSubscription) Done() <-chan struct{}
func (*StateSubscription) Err() error
```
Bind canonical source list exactly once in normal composition before desktop Publish. StartupSession subscribes instead of calling setters; mobile Attach caller subscribes explicitly with 4096. Add Deps.StateFanout. Preserve TryChanged optional interface (true iff at least one publisher accepted); false/no clients is not authority rollback. Retain config unsubscribe in host owner. No source setter per reconnect.

Reuse one router publisher, independent sequences, coalesce latest received revision by topic/scope. Count union of pending/in-flight keys, not separate allowances. Desktop zero retains current policy. Overflow retires only mobile subscriber, fences posts, closes Done, emits cause then transport closes/resyncs. Stop removes/fences; Close joins admitted posting body. No wildcard invalidation or replay backlog. No blocking callbacks/I/O/logging under registry locks or recursive logging on authority stack.

Export ErrStateFanoutClosed, ErrStateSourcesAlreadyBound, ErrStateSubscriberDuplicate, ErrStateSubscriberClosed, ErrStateSubscriberOptions, ErrStateSubscriberOverflow. Reject nil router/source, negative bound, duplicate subscription; validate all sources before binding. Setters provide no acknowledgment. Host shutdown releases config source and closes fan-out; mobile retirement never closes shared sources.

## Socket, transport and recovery

One text message is existing nested {kind,payload:{schema_version,correlation_id,payload}}; preserve seam.PageChannel and schema router. No new acceptance ACK.
```go
type PageChannelOptions struct {
 ReadLimitBytes, WriteLimitBytes, QueueLimitBytes int64
 QueueLimitMessages int
 WriteTimeout, PongTimeout, PingInterval time.Duration
}
func NewSocketPageChannel(*websocket.Conn, PageChannelOptions, *slog.Logger) (*SocketPageChannel,error)
func (*SocketPageChannel) Serve(context.Context) error
func (*SocketPageChannel) Close() error
func AssetHandler(fs.FS) (http.Handler,error)
type ServerOptions struct { Address string; Handler http.Handler }
func StartServer(context.Context, ServerOptions) (*Server,error)
func (*Server) Close(context.Context) error
```
Use existing gorilla/websocket dependency. Limits: 64 MiB complete inbound/outbound message; 128 MiB AND 64-message output queue; write 10 s, ping 15 s, pong 45 s. Ordinary bridge 1 MiB and exceptional Palace limits remain. Browser max message/buffer 64 MiB. PostToPage only enqueues, never blocks authority on remote I/O; overflow/write failure closes this viewer with cause. One reader/writer; Close idempotently unblocks pumps. Malformed/binary/oversize frames close with protocol/size reason; qualified schema failures use bridge errors. Finite outbound refusal is visible, not truncation or reconnect loop.

Install router/binding, queue HostReady first, install subscription before initial reads, then allow inbound dispatch. Ready includes host incarnation stable across viewers in one process, not per-view HostID used as process marker. Add HostReady.host_incarnation (host-minted once). Socket open != ready != reconciled. Gate any early state publisher posts behind ready queue ordering.

```ts
interface HostChannel {
 postMessage(message: string): void;
 addEventListener(type: 'message', listener: (event: {data: unknown}) => void): void;
}
type ChannelStatus = Readonly<{epoch:number; phase:'connecting'|'open'|'closed'; cause?:string}>;
interface SocketHostChannel extends HostChannel {
 status(): ChannelStatus;
 subscribeStatus(fn:(s:ChannelStatus)=>void):()=>void;
 close():void;
}
type SocketLimits = Readonly<{maxMessageBytes:number; maxBufferedBytes:number}>;
function createSocketChannel(url:URL, limits:SocketLimits, epoch:number):SocketHostChannel;
type TransportOptions = {mode:'native'} | {mode:'browser'; channel:SocketHostChannel};
```
createTransport(options?) retains native default. Browser explicitly selected at bootstrap, never by failed native probe or window.gormlinHost spoofing. Optional Transport connection/subscribeConnection/replaceChannel methods use those types. Stable Transport/HostClient survives replacement; remove/fence old forwarders by epoch; clear ready cache/waiters. SendResult failure adds delivery:'unsent'|'uncertain' and cause; ok means local submission only.

Pending settlement has one take-and-settle cleanup for reply/error/timeout/throw/disconnect, clears timers/maps exactly once including indefinite requests. Before send capture RequestObservation {correlation_id,schema_version,epoch,delivery,command_id?,message_id?,message_generation?,conversation_id?,operation_id?,frame_cursor?,host_incarnation?}. HostClient exposes subscribeRequestObservations and unresolvedRequests snapshots. Bookmarks separate from promises; never replay. Definitely pre-submit refusal is unsent; otherwise lost mutation reply uncertain. Exact accepted event retains host operation ID. Generic error after potential effect is not negative proof. Preserve drafts and uncertain indicators; no global send lock.

BookmarkStore provides record(observation), resolve(correlationID,outcome), snapshot(), subscribe(listener), dispose(). Per-tab session storage holds minimal IDs only, no prompts/auth/bodies; failures visible. Bound 1024 unresolved records: refuse new mutation locally before submission if no room, never evict uncertain records. Existing controller draft remains through reconnect/navigation; reload draft persistence is not newly promised.

createReconnectController({connect,client,refreshViews,reconcileRequests}) returns start/stop/snapshot/subscribe. Snapshot phases connecting/offline/reconnecting/recovering/ready. Single bounded jittered backoff (0.5–30 s), old epoch fenced. Auth denial returns pairing/sign-in state; protocol/oversize errors require deliberate retry. refreshViews(epoch):Promise<void> restores exact desired conversations with new attachments, hydrates using existing reducer, scans/acks contiguous frames, rereads mounted Board/Jobs/Admin. Dirty invalidations during refresh trigger reread; ready only after selected required reads succeed. New host incarnation resets process-local cursors.

reconcileRequests(epoch):Promise<void> uses exact command/message identity: hydrate active dispatch, pending frames, then completed frames from pre-send cursor (or zero), pages <=100 through has_more/through_sequence. Match host operation ID, not client proposal. Transcript fallback only exact first-generation message plus assistant response evidence; user row alone, hardcoded generation=1 or empty ReceiptID proves nothing. Empty/unavailable reads, host restart or ambiguous receipts remain uncertain. Board/Jobs/Admin use existing exact receipt readers where available; value refresh alone cannot attribute a command. No generic mutation-status authority is invented. Reconnect exceptions to read-only are intentional reattachment and acknowledgments.

## Access, config and media

Canonical seam LANAccessConfig fields: Enabled bool, Listen/Origin/TLSCertFile/TLSKeyFile string with snake_case JSON. Config.LANAccess and ConfigView.LANAccess value; ConfigPatch.LANAccess pointer replaces full selection. Existing config read/apply and watched-file/catalog path only. CLI explicit --lan-enabled/listen/origin/tls-cert/tls-key seeds once; defaults never overwrite persisted settings. Disabled remains repairable despite invalid old cert paths.

Enabled listen IP literal+port; canonical https origin, no userinfo/path/query/fragment/wildcard, same port, no proxy headers. Absolute cert/key, preflight pair/hostname/validity. TLS >=1.2, external certificate provisioning/device trust. Prime chooses actual hostname/cert setup before A13; not fabricated here.
```go
// lanaccess Manager is host lifetime, shared dependencies borrowed
func (*Manager) Apply(context.Context, seam.LANAccessConfig, uint64) error
func (*Manager) State() seam.LANAccessState
func (*Manager) Close(context.Context) error
func (*Manager) BeginPairing(context.Context, seam.OpaqueID) (seam.LANPairingChallenge,error)
func (*Manager) RevokeSession(context.Context, seam.OpaqueID, seam.OpaqueID) error
type RequestClass uint8 // Pair, SessionMutation, Upgrade, Media, Static
type Identity struct { SessionID seam.OpaqueID; ListenerGeneration uint64; ExpiresAt time.Time }
func (*Manager) Authorize(*http.Request, RequestClass) (Identity,error)
func (*Manager) CheckSession(Identity) error
func (*Manager) OnRevoked(seam.OpaqueID,func()) func()
```
State projects desired/active revision, generation, disabled/starting/serving/failed, actual address/origin/cert expiry, pending effect, safe cause, non-secret session summaries. Failed preflight retains old active service and reports both desired error and actual state. Same-address swap quiesces LAN only, attempts restoration on bind failure. Disable always fences/closes/revokes regardless of bad cert. One config SubscribeConsumer("lan-access") off authority locks; same-value Save retries failure. No cert watcher product.

seam.LANAccessControl ReadLANAccess(ctx)(LANAccessState,error), CommandLANAccess(ctx,LANAccessCommand)(LANAccessReply,error). Commands command_id/action(pair,revoke,revoke_all)/session_id; existing bridge envelopes with gormlin.lan.access.read.v1 and .command.v1. Trusted native/lan transport stamping in Deps; not page-selectable. Pair command native-only; other management allowed authenticated LAN. Bounded idempotent command receipts; pairing secret only in live requesting desktop response/component, explicit narrow exception to PageChannel no-secrets wording, never diagnostic payloads.

One active random 10-char unambiguous base32 code, 120 s, five failures invalidates; renewal replaces. POST /lan/pair JSON {code,label?}, <=4 KiB/80 printable label chars; exact Origin + X-Gormlin-LAN:1 + JSON type. Throttle peer 10/min and global 60/min, bounded buckets, Retry-After. Success atomically consumes code; 32-byte random session token, digest only server-side; max16 sessions. Cookie __Host-gormlin_lan Path=/ HttpOnly Secure SameSite=Strict, 8h absolute, no Domain/renewal/token URLs/localStorage. Restart requires pairing. Lost exchange reply never auto-replays consumed code. Separate unauthenticated pairing form loads public shell only, not backend data.

POST /lan/logout guarded, expires cookie and revokes server session. Revoke/expiry closes matching WSS 1008 and denies delivery/commands/media; accepted work survives. CheckSession before each inbound admission and private delivery; subscribe revocation then recheck. Max4 sockets/session,32/listener. Host/TLS exact configured origin; WSS /lan/bridge requires exact Origin, absent/null rejected, no CORS. Static GET/HEAD public packaged assets only. Media session required; Origin if present exact; absent requires exact-origin Referer or Sec-Fetch-Site same-origin; cross-site/same-site refused. Referrer-Policy same-origin; dynamic no-store/nosniff. No offline transcript cache.

D01 handlers accept canonical object/artifact identity only, reuse existing URI grammar/MIME rules and objects.Store verification; enforce canonical containment including symlinks on the LAN adapter, never arbitrary path/FileServer on storage roots. Routes /lan/objects/sha256/{aa}/{bb}/{digest} and /lan/artifacts/{owner}/{name}; active content downloads as attachment. Handler constructor NewMediaHandler(objects *objects.Store, artifactRoot string, log *slog.Logger) (http.Handler,error): artifactRoot is host-supplied and canonicalized once, never accepted from a request. internal/browser/cef/external_resources.go is the observed existing resolver, not an exported HTTP handler: reuse its exact two-component artifact/image grammar and four-component object grammar in the adapter, retain 32 MiB bound and external_resource_mime.go/download rules. That CEF code does not prove per-file symlink containment or object digest verification. LAN must resolve/check canonical containment before opening, use objects.Store.Read with actual bounded stat size and digest Ref for objects, and refuse corrupt/missing/nonregular files with actual causes. No claim that CEF already enforces these stronger LAN checks. D03 mediaURL(uri:string,surface:'desktop'|'lan'):string preserves durable URI and projects same-origin URL only.

D02 uses existing gormlin.image.import.v1 and ImageImportHandler; no new upload endpoint. Add Service.RetireOwner(owner string) error only for exact unfinished upload ownership if expiry is insufficient for immediate cleanup; bridge retains owner keys per viewer and retires them after admission drain. Ready objects/accepted operations survive. D04 File picker feeds existing useComposerImages upload with captured draft/attachment proof. Respect current 8MiB file/7,500,000 image/8 files/20MiB total/256KiB chunks. Device unsupported image formats produce existing visible cause; no fabricated conversion success.

ClientCapabilities canonical seam + generated HostReady: surface desktop|lan; panes; browser/native_window_controls/native_file_pick/native_clipboard/native_zoom bool; lan_access_manage true for paired LAN; lan_pair_display native only; image_import matches actual wired importer. LAN exact four panes, all native presentation flags false. Missing LAN capabilities block shell. Native desktop reports actual installed capabilities. Host-side schema/action policy refuses BrowserControl, StageRect, WindowControl, ShellZoom, native file picker and native pointer/focus/clipboard presentation events; keep host workspace and Admin backend operations explicit. No blanket "native" substring denial.

## Composition, diagnostics and acceptance

B12 owns all initial cmd/gormlin composition, one host fan-out, borrowed authorities, per-view immutable deps and host-incarnation. D08 and A13 serially extend that composition; no concurrent cmd owner. M08 owns shell joins; A12 owns GeneralPanel join. File ownership map is executable planning, not implementation.

Every leaf logs its actual admission/lifecycle/refusal cause with connection/endpoint/epoch/command/operation as available, never prompts, cookies, codes, key material or transcript bodies. Human UI gets connection/status/remedy, logs hold receipts. Bounds fail visibly; siblings continue.

B12 first packaged loopback chat witness; A13 trusted TLS phone/tablet chat/image witness. V01–V08 use actual final route/build and independent authority/far-side observation, induced failure and unaffected desktop sibling; V09 independent evidence review. Construction/type checks cannot substitute. Physical devices/trust/reachability and chosen certificate remain prime prerequisites. No listener, server, implementation or device was exercised in this contract task.
