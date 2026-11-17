# P03 — Network readiness and reconnect reconciliation

Work class E: proposed construction contract, not implementation or runtime evidence.
Consumer: P05, then B04/B06/B07/B08/B09 and their B11/B12 composition consumers.
Only this fragment is owned by P03. Access policy belongs to P04; endpoint and
attachment lifetime to P01; state fan-out to P02.

## Evidence baseline and boundary

Observed clean task worktree HEAD: `80f1d4108a5d3b16de401b805d6bcd7cd4c57d62`.
The supplied `364948d140d5b30ecf51db25660a9a3c083fc780` is its parent.
The intervening commit changes nine DAG/skills files, not the inspected seams.
No reset, implementation, server start, listener change or main-checkout edit.

CLAUDE.md and ignored contracts are absent from this task checkout. Read the
main checkout's CLAUDE.md and `contracts/catalog/wire-contract.v1.md` and
`conversation-workflow.v1.md` read-only. Their independent execution,
correlation, exact attachment and no paid replay rules inform this fragment.
The older workflow document describes durable frames/SQLite; current
`internal/conversation/journal_book.go` and `frame_store.go` explicitly retain
dispatches/frames in process, with committed transcript files surviving exit.
This fragment does not promise the older persistence model or introduce a new
store. P05 must carry this observed recovery limitation into its sealed contract.

Source findings (symbols are preferable anchors to shifting line numbers):

| Existing source | Observed behavior / implication |
|---|---|
| `internal/seam/page_channel.go: PageChannel` | Exactly PostToPage(module, kind, payload) and OnPageMessage(handler); no connection lifecycle or acknowledgment API. Preserve it. |
| `internal/bridge/envelope.go: Decode, OutboundWire` | Split kind/raw at Go boundary; validates schema/kind/correlation. Socket bytes must preserve existing nested form. |
| `frontend/src/bridge/transport.ts: createTransport, decodeInbound` | Native gormlinHost then chrome.webview; captured host state, shared WeakMap transport, cached ready event. send success means local post returned, not authority acceptance. |
| `frontend/src/bridge/client.ts: requestNow, handleInbound, ready, send` | Pending correlation map and reply-schema checks; default 10-second deadline; accepted event settles send. No disconnect hook. Synchronous send throw leaves timer/map cleanup incomplete. send mints command/message IDs internally and deletes operation bookkeeping on rejection. |
| `internal/message/send.go: Authority.send` | Host mints operation/trace IDs. Client-proposed operation ID is not the authoritative lookup key. command_id and message_id remain useful exact identities. |
| `internal/message/send_finish.go: finishAcceptedSend`; `dispatch.go`; `tool_context.go: dispatchToolContext` | Accepted job enters authority queue; dispatch context is based on Background, not a page socket. Preserve that lifetime. |
| `internal/bridge/sink.go: PageSink.post` | Closed page is logged via io.ErrClosedPipe; failed delivery does not retract execution. |
| `internal/seam/conversation_wire.go`; `internal/bridge/route_conversations.go` | Existing hydrate / frames / ack routes use an attachment; host stamps Endpoint. No new network CRUD API needed. |
| `internal/conversation/journal_hydration.go`, `journal_state.go` | Hydrate returns transcript, snapshot_sequence, pending_frames and active dispatches with command_id/operation_id. Completed operations are excluded from pending-frame hydration. |
| `internal/conversation/journal_frames.go: ReadFrames` | Non-pending frame read includes completed-operation frames; pages 1..100, after_sequence, through_sequence, has_more. Hidden metadata is filtered; through_sequence is a scan cursor, not number of visible frames. |
| `frontend/src/shell/useConversationJournal.ts`, `conversationControllerState.ts` | Existing hydrate/merge, dedupe, attachment/epoch fences, frame paging and acknowledgment. Reuse, do not create another transcript reducer. |

All above are source observations. No socket, iPhone/iPad, disconnect or
production behavior was exercised in this E task.

## Wire and readiness: invariant shared by all five leaves

One WebSocket **text message** is one existing native message:

```json
{"kind":"command","payload":{"schema_version":"gormlin.message.send.v1","correlation_id":"opaque-request-id","payload":{}}}
```

The empty inner payload above illustrates nesting only; an actual send carries
its existing complete schema. Do not flatten socket JSON, double-wrap Go
PostToPage output, rename schemas, or use correlation_id as command identity.
No new socket acceptance ACK, mutation endpoint, replay token or event journal.
WebSocket ping/pong is transport liveness only.

Three distinct observations:

1. Socket open: bytes can be attempted. This is not host ready.
2. A fresh, validated `gormlin.host.ready.v1` from this connection: router and
   viewer binding are installed. Existing payload and host-owned identity.
3. Reconciliation finished: current selected view has authoritative state.
   Only this permits B10 to show ready. It does not mean every old mutation has
   a known outcome; unresolved actions remain visibly uncertain.

Connection generation is a monotonically increasing **local adapter epoch**,
not a wire field, endpoint identity or authority revision. Drop callbacks from
older sockets. Invalidate cached ready and old ready waiters on loss. Never
replay a cached host-ready from a previous epoch. A reconnect always waits for
a new ready event, even if endpoint IDs happen to match.

## B04 — Go socket PageChannel

Proposed file: `internal/lanui/page_channel.go` (split codec/pump helpers if
needed). No listener, access guard, authority store or cmd/gormlin edits.

Proposed package surface:

```go
type PageChannelOptions struct {
    ReadLimitBytes int64
    WriteLimitBytes int64
    QueueLimitBytes int64
    QueueLimitMessages int
    WriteTimeout time.Duration
    PongTimeout time.Duration
    PingInterval time.Duration
}
func NewSocketPageChannel(conn *websocket.Conn, opts PageChannelOptions,
    log *slog.Logger) (*SocketPageChannel, error)
func (c *SocketPageChannel) Serve(ctx context.Context) error
func (c *SocketPageChannel) Close() error
// SocketPageChannel implements seam.PageChannel.
```

Use the existing `github.com/gorilla/websocket` dependency (`go.mod`, currently
v1.4.2 indirect); `websocket.Conn` refers to that package. No library upgrade
is required by P03. Construction takes an already-upgraded,
policy-approved connection; B05/A06 own HTTP upgrade and P04's guard. Options
must be positive and validated, not silently unlimited. Proposed initial
shared limits: 64 MiB per complete inbound/outbound message, 128 MiB/64 messages
per Go output queue, 10-second write timeout, 15-second ping and 45-second pong
timeout. Browser bufferedAmount plus next message may not exceed 64 MiB.
These are proposed resource bounds, not measured traffic requirements; P05
seals them once across B04/B05/B06. The 64 MiB input bound accommodates the
existing 48.5 MiB Palace JSON ceiling. A finite bound refusal stays explicit.

Install OnPageMessage and the B11 router before Serve starts dispatching.
B11 posts the existing ready envelope after its own dependencies/viewer binding
are installed. Ready must precede ordinary outbound application traffic; queue
early invalidations until then or coalesce them via P02.

One reader, one ordered writer, bounded queue by both bytes and count.
PostToPage marshals once and enqueues without waiting for remote I/O. Queue
admission is not delivery. Closed channel returns io.ErrClosedPipe; queue
overflow/write deadline/serialization failures log exact cause and close this
connection, so the client cannot mistake dropped frames for a healthy session.
Never block a provider sink or another viewer behind this socket.

Read size is bounded before decoding; require one JSON object with string kind
and raw payload object, then pass kind/raw through the existing router Decode.
Malformed outer JSON/binary/oversize input closes this socket with a protocol/
size reason; log byte count and cause, not body. Valid outer envelopes with
bad schema/inner fields receive the existing typed bridge refusal. Correlation
is retained only when it can actually be parsed.

The network read ceiling must accommodate the existing exceptional Palace
memory JSON limit plus outer-wrapper overhead; ordinary 1 MiB qualification
remains in `bridge.rawMessageLimit` (`message_limit.go`). Do not apply the
ordinary inbound limit to outbound transcript/hydration replies. Oversize
outbound replies fail observably; no truncation or endless automatic reconnect
loop to fetch the same impossible reply. P05 chooses an outbound ceiling
consistent with the existing reply producers and records that limit.

Close is idempotent and releases pumps/timers/queued bytes. Serve's context
owns socket I/O only. Socket close invokes viewer cleanup supplied by B11/P01,
never global lane retirement, Authority.Close, message Cancel, or shared-source
replacement. Already admitted lane work must not acquire the socket's context
as its effect lifetime.

## B06/B07 — Browser channel and transport selection

B06 proposed files: `frontend/src/bridge/socketChannel.ts` and, if needed,
`hostChannel.ts` for shared types. B07 alone owns edits to `transport.ts`.

Export the existing structural NativeHostChannel as `HostChannel` without
changing its two required methods. Add this socket-only lifecycle contract:

```ts
type ChannelStatus = Readonly<{
  epoch: number;
  phase: 'connecting' | 'open' | 'closed';
  cause?: string;
}>;
interface SocketHostChannel extends HostChannel {
  status(): ChannelStatus;
  subscribeStatus(fn: (value: ChannelStatus) => void): () => void;
  close(): void;
}
type SocketLimits = Readonly<{ maxMessageBytes: number; maxBufferedBytes: number }>;
function createSocketChannel(url: URL, limits: SocketLimits,
  epoch: number): SocketHostChannel;
```

Each B06 instance opens exactly one socket; no reconnect timer and no offline
send queue. Messages reach the same native-shaped `message` listeners.
postMessage throws a typed definitely-unsent error when not OPEN or when
serialization/size/buffer admission is rejected before WebSocket.send. Any
exception without proof that no bytes were submitted is conservatively
uncertain. Returning normally only establishes attempted handoff to the
browser socket buffer. Bound bufferedAmount and inbound message bytes too;
overflow closes the socket with the same observable recovery requirement.

B07 adds explicit `TransportOptions` selecting native or a supplied browser
channel, e.g. `createTransport({ mode: 'browser', channel })`; no WebSocket
opened merely because native probing failed. Default/native retains current
gormlinHost/chrome.webview behavior and WeakMap sharing. B12 supplies browser
bootstrap mode and same-origin socket URL; no credentials in the URL. No
assignment to window.gormlinHost that disguises network mode as native.

Add an optional lifecycle capability to Transport so existing native/test
implementations remain compatible:

```ts
connection?(): ChannelStatus;
subscribeConnection?(fn: (value: ChannelStatus) => void): () => void;
replaceChannel?(channel: SocketHostChannel): void; // browser mode only
```

B09 mints increasing epochs and calls replaceChannel with each new B06 instance.
B07 retains one Transport and HostClient, detaches the previous lifecycle/message
forwarders, invalidates its ready cache, and fences forwarding by epoch. Existing
HostChannel has no removeEventListener requirement: socket-specific forwarding
must be detachable or inert after replacement and released on socket close.
No pending request or unresolved bookmark is lost by replacing the whole client.
B07 must install forwarders before the new socket can deliver host-ready.

For browser mode, `state()` is live: no-host while connecting/closed, host
while open. This allows recovery reads once fresh host-ready arrives; it does
not itself enable mutation controls. B09 owns the separate recovering/ready UI
state. Subscribe once before connecting/message delivery; unsubscribe must
remove its own callback. Cache host-ready only within the current epoch.

Extend SendResult's failure with a typed code/cause and
`delivery: 'unsent' | 'uncertain'`; preserve `{ok:true}` compatibility and
its meaning of local submission, never acceptance. B08 consumes both returned
failure and caught throws. Lifecycle notifications and typed failures are
local interfaces, not new bridge schemas.

## B08 — Settle pending requests without canceling authority work

Proposed new helper: `frontend/src/bridge/pendingRequests.ts`; B08 owns the
integration into `client.ts` and additive types in `clientTypes.ts`.
Keep the existing request signature/reply-schema validation.

Track each pending record's correlation, schema, kind, epoch, local submission
state, timer and available command/message/conversation identity. Register it
before send (a synchronous native reply must still work). All completion paths
share one take-and-settle function: success, host error, invalid reply,
timeout, send failure and disconnect. Delete map entry and clear timer exactly
once, including synchronous throws and infinite-deadline enrollment requests.

| Knowledge | Settlement on loss/deadline |
|---|---|
| Unsent: queued locally or positive pre-send refusal | Reject as transport unavailable with delivery=unsent. Keep draft. No server effect claimed. |
| Submitted, no qualified acceptance/result | Reject waiter with delivery=uncertain for mutations. Preserve reconciliation identity; do not call it failed/cancelled. A timeout means reply missing, not effect absent. |
| Accepted: exact accepted event with state=accepted, or retained authority evidence | Preserve accepted operation identity and running/result projection; disconnect cannot undo acceptance. Reads reconcile progress. |
| Qualified host rejection/terminal result | Preserve that specific outcome. An accepted-schema event with state=rejected is not accepted work. Generic bridge error after a possible effect is not proof of no effect. |

Read waiters also settle immediately; B09 issues fresh reads with fresh
correlation IDs. Do not migrate pending promises onto a new socket, replay
commands or keep mutations queued for connectivity. Read-admission queues
must wake/drain to unsent failure when offline, rather than hang until a
never-arriving slot. Ready promises from the old epoch reject and stale ready/
coordinates cannot authorize a send.

Proposed local `RequestObservation` records: correlation_id, schema_version,
epoch, delivery, command_id?, message_id?, message_generation?,
conversation_id?, host operation_id?, and pre-send frame scan cursor. Expose
`subscribeRequestObservations(listener)` plus a current unresolved snapshot
on HostClient, or an equivalent injected recorder owned by B08. B09 consumes
this identity before send(), not after its Promise resolves. Preserve it on
timeout/disconnect; do not delete it with today's operations-map catch path.

No second authoritative store: these are client reconciliation bookmarks.
Keep across component navigation/reconnect; retain minimal identifiers in
per-tab session storage if a page reload is supported, without input, tokens,
route credentials or arbitrary response bodies. Storage failure is explicit;
do not claim crash/reload recovery without retained identities. Never silently
evict an unresolved identity to meet a cap.

Late events can update the matching unresolved record but cannot settle a
Promise twice. Old socket callbacks are fenced; a newly read authoritative
result can reconcile the same action without re-executing it. Uncertain
actions do not impose a global send lock: preserve the old draft/status and
let the host adjudicate a distinct, deliberate new command.

## B09 — Reconnect and reconcile using existing readers

Proposed owner: `frontend/src/bridge/reconnectController.ts`; shell join in
`frontend/src/shell/useHostConnection.ts` (new) and the existing conversation
journal/controllers. These are ownership suggestions for P05 to assign; B09
must call existing reducers/readers rather than duplicate their state.

Proposed `createReconnectController({ connect, client, refreshViews,
reconcileRequests })` exposes `start()`, `stop()`, `snapshot()` and
`subscribe()`. Snapshot phases are connecting/offline/reconnecting/recovering/
ready with local epoch and typed cause. B10 only renders this projection.
One owned retry timer with bounded exponential backoff/jitter; online/visible
can prompt a reconnect check, not prove connectivity. Stop disposes timer and
current channel. Access refusal/revocation and protocol/size failures must not
be retried in a hot loop; P04 provides access-state decisions.

For each new connection:

1. Fence old callbacks/pending requests; await fresh host-ready. Do not use
   lastReady() from the previous epoch. Validate endpoint identity as P01
   requires; identity-invalid readiness remains unavailable.
2. Restore the client's own selected conversation/view and draft. Use P01's
   attachment binding, and existing conversationResume only where a fresh
   attachment is required. This is a deliberate reattachment operation,
   not replay of an uncertain user mutation. It never changes Main.
3. Hydrate each required attached conversation through conversationHydrate.
   Reuse hydrateController and its transcript/pending-frame coverage handling.
   Ignore replies whose connection/attachment/controller epoch no longer
   matches. Detect host incarnation change using host-owned ready identity;
   on a change, reset process-local frame cursors and rehydrate from zero.
4. Read conversationFrames after the authoritative hydration/scan boundary,
   following through_sequence/has_more in bounded pages until caught up.
   Acknowledge only merged contiguous delivery evidence using conversationAck.
   Existing useConversationJournal reads batches of ten pages and schedules
   continuation: preserve yielding and explicit gaps/errors.
5. Refresh visible Board/Jobs/Admin from their existing clients/state-topic
   reads: pushes during disconnection were missed. Install subscriptions
   before refreshing and retain a dirty flag for invalidations arriving during
   refresh. P02 supplies fan-out; B09 must not invent a second event log.
6. Publish ready when the selected view's required reads succeed. A read
   failure leaves stale/recovering state with its cause and a retry path.
   Other views refresh when opened. An unresolved historical action remains
   uncertain even when connectivity and the current view are ready.

### Exact uncertain chat-send lookup, without resend

Retain command_id, message_id/generation and conversation_id before submission.
Do not use the client-proposed operation_id to locate the host operation.

- Query conversationHydrate for the exact fresh attachment. A dispatches entry
  matching command_id establishes the host operation_id and retained admission
  state. Active is not proof of remote provider liveness.
- Match pending accepted/result frames by exact command_id (including causal
  command identity) and message identity. Acceptance state must actually be
  accepted. Never correlate by text, timestamps or current selection.
- If already completed, hydration may omit that accepted frame. Read
  conversationFrames from the pre-send scan cursor (or zero when unavailable)
  with limit <=100 and follow has_more. ReadFrames uses pending=false, so
  same-process accepted and terminal frames remain readable. Use this scan
  for identity reconciliation, not for rendering committed deltas twice.
- A paired transcript entry matching the exact original MessageID in the exact
  conversation can supply retained outcome and optional operation_id. Require
  its assistant Response/operation evidence, not a user-only row: current
  `transcript_seam.go: transcriptToSeam` initializes user rows as completed
  before seeing an assistant. It currently hardcodes MessageGeneration=1 and
  does not populate ReceiptID, so neither field proves a retry generation or
  terminal receipt. Use this fallback for ordinary first-generation sends only;
  higher generations/absent or ambiguous ownership remain uncertain. Do not
  manufacture a receipt from a zero-value field.
- No exact observation means **uncertain**, never unsent. The original command
  might still be queued when the read runs. Subsequent invalidations/explicit
  refresh can resolve it. A successful empty read is not a negative receipt.

Precise gap: the inspected bridge conversation routes expose no generic
read-only command-status query guaranteeing a positive or negative answer for
all mutations. Hydration dispatches includes only active intents; frame and
command ownership books are process-local (`journal_book.go`,
`frame_store.go`). After host restart, a send without a retained matching
transcript row cannot be proven absent through these readers. Lost identities,
pre-admission work, hydration_frame_limit, unavailable reads and ambiguous
matches also remain uncertain. Do not infer that today's command conflict
protection makes a resend safe across restart. `journal_admission.go`
explicitly says an already-admitted command should be inspected, not resent.

For Board/Jobs/Admin mutations, use each action's existing exact receipt/status
reader when available. A fresh value alone does not prove this command caused
it. No generic replay, including a command that happens to be documented
idempotent; P03's reconnect controller performs reads only except deliberate
attachment restoration and applied frame acknowledgment. Unresolved action
status remains visible. Adding a universal command-status API/persistence is
not required by this fragment and cannot be smuggled into B04/B06.

## Observability and later capability evidence

Implement diagnostics with behavior: connection epoch, viewer identity from
host, schema/correlation, queue counts/bytes, close category, local submission
classification, authoritative command/operation match, hydration cursor and
remaining uncertainty. No socket URL secrets, cookies, prompts or frame bodies.
Surface transport-unavailable / outcome-unknown / stale-state plainly; detailed
receipts belong in logs. A write admitted to a local queue is never logged as
delivered or accepted.

B12/V01 must later observe on the assembled route: loss before send; loss
after send before acceptance; loss during accepted streaming; completion while
offline; repeated reconnect; stale old-socket reply; malformed/oversize input;
slow writer; unavailable hydration; host incarnation change. Reconcile the
same command without a duplicate provider call, recover committed view, and
show an unaffected desktop/sibling operation. Native transport behavior and
desktop Browser/agent browser tools remain unchanged. Mobile navigation and
Browser exclusion are outside P03 and remain required by the parent scope.

## P05 sealing points

Seal the proposed existing-library adapter/options and path/constructor names across B04/B05/B06;
join P01's viewer/attachment lifecycle and P02's invalidation fan-out into the
readiness ordering. Carry the exact same-process lookup and restart-negative-
evidence gap, plus B08's pre-send identity capture, into B09's brief.
No human-only scope contradiction was found requiring a hold. This contract
does not claim a running LAN capability or universal mutation reconciliation.
