# P01 — client endpoint binding and viewer retirement

Status: proposed construction contract, work class E; source inspection only. Consumer: P05, then B01/B11. No implementation, server start, LAN exposure, or runtime witness performed.

## Baseline and boundary

Inspected clean task worktree `P01-d118c036-a1` at `80f1d4108a5d3b16de401b805d6bcd7cd4c57d62`. Supplied base `364948d140d5b30ecf51db25660a9a3c083fc780` is its parent; intervening commit changes DAG/skills, not this seam. The task worktree contains no CLAUDE.md/AGENTS.md (including ignored-file search); applicable ancestor `C:/Users/jeffr/.gormlin/scratch/wt-f03/CLAUDE.md` was read. Current contracts read: `internal/seam/conversations.go`, `conversation_selection.go`, `conversation_window_state.go`, plus their bridge/store implementations below. This fragment alone is the write-set.

Reuse the existing packaged React UI, bridge schemas, conversation store and Go authorities. Each simultaneously live client view has its own endpoint, attachments and navigation. Shared conversations, model choices and accepted operations remain shared authority facts. P02 owns state fan-out; P03 owns transport/recovery. This fragment specifies only their binding/retirement boundary, not a recovery protocol.

Mobile exposes Chat/Board/Jobs/Admin, never offers or mounts Browser, and maps a saved Browser selection to Chat. That UI rule does not disable desktop Browser or agent browser tools. B01 must not copy desktop shell/browser callback ownership into a mobile binding; it must not mutate shared authority/tool registries to enforce a surface restriction.

## Source-established behavior and gaps

| Source/symbol | Evidence and consequence |
| --- | --- |
| `cmd/gormlin/window_normal_bridge.go`, `normalComposition.bridgeDeps` | Normal Deps uses `Endpoint: &w.surface.Endpoint`, shared Store/Conversations/Journal and one message authority. A shallow Deps copy retains the desktop endpoint pointer unless explicitly replaced. |
| `internal/bridge/route_conversations.go`, `conversationRequest`, `bindSendOrigin` | Bridge stamps its endpoint over page input, including attachment-coordinate reads and send origin. Reuse that stamping; do not add a page-supplied authority identity. Send origin currently requires kind `local-gui` in `conversation/journal_admission.go:BeginDispatch`; mobile remains that operator origin kind, with client type recorded separately in diagnostics. |
| `conversation/endpoints.go`, `principal.go`, `attachments.go` | OpenEndpoint creates a fresh EndpointID and reads the data-root operator principal. Open attachments are indexed by endpoint and conversation. All clients of this operator share PrincipalID; inventing one principal per device would change ownership semantics. |
| `conversation/selection.go` and seam selection comment | Selection actually indexes `live.selections[PrincipalID]`. Different endpoints alone do NOT isolate selection. |
| `conversation/window_state.go`, `window_state_command.go` | All window reads/writes use the one saved `sectionWindow` entry. Endpoint is not a storage discriminator. BindPrimaryConversationWindow must remain desktop-only. |
| `bridge/route_agent_continuity.go:continuityRequest` | Existing window/selection schemas pass the endpoint to the same store through optional interface assertions. Keep these schemas and authority routes; change their endpoint-scoped storage resolution. |
| `conversation/catalog_mutations.go:ResumeConversation` | Resume opens an attachment without changing the standing route. Use resume for navigation. New/Promote and explicit agent-route selection are shared product mutations, not ordinary navigation. |
| `conversation/attachments.go:ValidateAttachment` | Current public method only looks up attachment ID. It does not prove endpoint ownership, matching conversation/revision or open status. `journal_frames.go`, `journal_hydration.go` also call ID-only validation. Endpoint stamping alone is insufficient isolation. |
| `conversation/endpoints.go:CloseEndpoint`, `endpoint_choice_fence.go` | Close fences new attachments/choice admissions, then closes this endpoint's attachments and increments revisions; it does not cancel message authority. Close can fail/cancel and must be retried rather than reported successful. |
| `conversation/orphan_process.go:RegisterEndpointProcess`, `journal_interrupted.go:interruptedOwner` | OS process identity can already be registered per endpoint. Interrupted-owner detection currently compares origin endpoint with singleton `currentEndpoint`; any different endpoint is treated as stopped before consulting IsOperationActive. That inference is invalid for a mobile viewer in the same process. |
| `message/tool_context.go:dispatchToolContext`, `bridge/sink.go:PageSink` | Dispatch context starts from Background; page-post failure is recorded without failing the operation sink. Useful existing behavior; no replacement dispatch engine needed. |
| `bridge/lanes_retire.go:Lanes.Retire`, `message/authority.go:Authority.Close` | These cancel/close execution ownership. Neither is a viewer-disconnect action. |

## Identity and ownership

A **client view** means one admitted page instance, including each independent browser tab. A cookie, IP address, user agent or shared device name is not its endpoint identity. The host creates a fresh SurfaceEndpoint for each binding using OpenEndpoint and a host-generated HostID, registers the actual serving Go process with RegisterEndpointProcess before accepting work, and holds an immutable endpoint value for the binding lifetime. The browser may receive identity as a receipt; it cannot choose or replace it.

One endpoint may attach to several conversations. Each attachment belongs to exactly that endpoint; the same conversation viewed on desktop/iPhone/iPad gets distinct attachments and acknowledgement watermarks. The shared operator PrincipalID is retained. Do not call SetCurrentEndpoint for each mobile connection: that singleton denotes the host executor, not the currently focused viewer.

Navigation state belongs to the client view, not the principal. Desktop retains its existing durable primary-window record. Mobile gets a store-owned ephemeral logical window bound to its endpoint; selection, tab order and active conversation use that binding. A new mobile binding starts empty/uninitialized and may resume the shared standing target as an initial default. It never seeds itself from the desktop primary-window state. Persisting/restoring a mobile view across transport loss is P03's choice; any replacement endpoint gets new attachments and must not reuse old proof. This contract promises no cross-restart mobile navigation persistence.

## B01 — proposed binding interface and construction seam

Add `internal/seam/conversation_viewer.go` with this narrow optional store port (existing wire types stay authoritative):

```go
type ConversationViewerStore interface {
    BindViewerConversationWindow(context.Context, SurfaceEndpoint) (WindowConversationState, error)
}
```

Implement it in new `internal/conversation/viewer_window.go`; keep binding/window state in the existing conversation package's process-local state, not a second store. Bind once, idempotently for the same registered live endpoint; allocate a fresh host-owned WindowID. Reject an unknown/closed/closing endpoint with CodeAttachmentStale. Never invoke BindPrimaryConversationWindow for mobile.

Update `selection.go` so live selection is keyed by EndpointID, including its revision; update the principal-scoped seam comment. Update `window_state.go`/`window_state_command.go` to resolve a bound viewer's ephemeral state first, otherwise use the existing explicitly bound primary window. Unknown endpoints must not silently fall through to the desktop slot. BindPrimaryConversationWindow explicitly records the desktop binding and retains existing durable restore semantics. No new JSON schema is needed. Store ownership and locks remain in conversation; do not implement a bridge-local shadow of these authority methods.

In new `cmd/gormlin/lan_client_binding.go`, propose:

```go
type lanClientBinding struct { /* private immutable endpoint + deps + lifecycle gate */ }
func (c *normalComposition) openLANClientBinding(ctx context.Context) (*lanClientBinding, error)
func (b *lanClientBinding) Endpoint() seam.SurfaceEndpoint
func (b *lanClientBinding) Deps() bridge.Deps
func (b *lanClientBinding) Retire(ctx context.Context) error
```

`openLANClientBinding` reuses the fully composed normal authorities; opens/registers/binds the viewer endpoint in that order. It owns a distinct endpoint allocation and replaces Deps.Endpoint with its address. Deps() returns a copy; callers treat Endpoint as immutable. Do not return the original desktop pointer, mutate `c.normal.deps.Endpoint`, construct a new message authority, or change `Store.currentEndpoint`. Keep the host-owned authority lifetime and request lanes; P02/P03 supply their own per-view delivery/subscription integration rather than re-registering single shared state sinks. Partial-open failure closes the newly created endpoint using a cleanup context independent of the failed request; preserve both original and cleanup causes in logs and retain failed cleanup for retry.

The composition caller supplies the binding's Deps to the existing bridge. Desktop-only BrowserControl/StageRect/ShellZoom/ShellPointerDown/window/clipboard/file-picker callbacks are not mobile-owned capabilities. P05 coordinates the exact mobile surface allowlist with its other fragments; no change to agent browser tools is implied.

**Attachment qualification is part of B01, not assumed existing.** Strengthen the canonical ValidateAttachment implementation to compare the registered endpoint's full identity, attachment EndpointID, ConversationID, revision and Closed state. Route client-provided attachment coordinates through it at the authority effect/read boundary: send admission, hydrate, frames, ack and detach, plus window writes that claim attachment proof. Where a legacy command has only AttachmentID, validate that attachment's endpoint/conversation/open state without inventing a wire revision field. New admission must also reject an endpoint that is closing. Coordinate validation and effect must obey the existing endpoint/choice fences so retirement cannot race a successful mutation through a stale check. Existing operation execution after acceptance must NOT repeatedly require its viewer attachment to remain open. Fail with CodeAttachmentStale and a precise underlying cause, never substitute the desktop attachment or another conversation.

Likely construction edits: `attachments.go`, `catalog_mutations.go`, `journal_admission.go`, `journal_hydration.go`, `journal_frames.go`, `native_live_state.go`, the selection/window files above, and the new composition file. P05 should shard these by write-set; this is a proposed interface, not permission for one worker to own every file.

## B11 — retirement and executor liveness

`(*lanClientBinding).Retire(ctx)` is the sole host-side viewer retirement entry point. P03 calls it when it has decided a binding is being retired, not for an ordinary temporary transport event that retains the binding. It is idempotent and serializes concurrent callers:

1. Atomically fence this binding's new inbound bridge requests. A request racing the fence either enters with a counted admission lease or receives CodeAttachmentStale (`viewer_retiring`); no partial admission.
2. Stop delivery/subscription ownership for this viewer via P02/P03's retirement hook. Do not close shared sources or other viewers.
3. Let this binding's already-admitted bridge callbacks finish admission/effects under host-owned context. A lease lasts through the asynchronous lane callback, not merely the return from Router.handleEnvelope. Never tie accepted work to HTTP/socket context, invoke shared Lanes.Retire/Close, Authority.Close, request cancellation, or job Stop here.
4. Once these callbacks settle, call Store.CloseEndpoint with this exact binding endpoint. Remove ephemeral navigation after successful closure. Retain endpoint/process provenance needed by accepted operations; attachment closure is not process death.
5. Return nil only after viewer resources and endpoint closure are complete. On timeout/failure keep ingress fenced, log the exact failed stage, retain the binding for host-owned cleanup retry and return the actual error. A later Retire retries unfinished steps. Do not report a failed close as success or leak an untracked endpoint.

B11's bridge-facing addition in proposed `internal/bridge/viewer_lifetime.go` is a small gate shared by the per-view inbound callback and lane completion:

```go
type ViewerLifetime struct { /* admission counter, retiring fence, drained signal */ }
func NewViewerLifetime() *ViewerLifetime
func (v *ViewerLifetime) Enter() (finish func(), err error)
func (v *ViewerLifetime) Retire(context.Context) error
```

Add optional `ViewerLifetime *ViewerLifetime` to bridge.Deps; nil preserves desktop behavior. Enter succeeds only before retirement, returns an exactly-once completion function, and covers the routed asynchronous callback (including lane refusal/cancel-before-start). Retire fences immediately and waits for those leases; it never cancels their execution contexts. `lanClientBinding.Retire` calls this gate before endpoint close. P05 must ensure the gate is attached at the actual asynchronous submit/completion boundary, not only synchronous router dispatch. It does not wait for provider turns or background jobs to finish.

Fix `conversation/journal_interrupted.go:interruptedOwner` as part of B11: retain policy-claimed executor precedence, resolve the origin's registered HostProcessIdentity and compare it to the current executor's registered process identity, not SurfaceEndpoint equality. Same-process origin (even a closed viewer) reaches the existing dispatchActivityReader.IsOperationActive decision. Missing process evidence or reader error stays an uncertain typed/reconcile result; it is never proof of stopped work. Preserve evidence-based handling of genuinely dead/different owners. Do not overwrite accepted origins with the desktop endpoint to bypass the check. `orphan_process.go` supplies the existing registration/lookup; retain these records while their operations can still be observed.

Survives retirement: accepted/queued authority operations, provider turns, tool execution, Jobs/DAG work, policy waits, shared conversation/model facts, transcript/result ownership and causal origin. Ends: that viewer's ingress, delivery ownership, navigation state and live attachments. Explicit user Stop and actual host shutdown retain their existing separate meaning.

## Observations required from the assembled capability

Construction must log binding open/refusal, process registration, navigation scope, retirement fence, admission-drain outcome, attachment-close outcome and cleanup retry with endpoint/host identity and cause. Operation receipts retain command/operation/trace identity; no secrets or message bodies in lifecycle logs. NewViewerLifetime counters must not become a second operation registry. Existing authority/job journals remain the result authority.

P05's later live witness must show desktop plus two mobile views navigating separately, same-conversation distinct attachment IDs, unchanged desktop selection after mobile navigation, and stale/foreign attachment refusal. Start a real turn, disconnect/retire its mobile viewer, then observe the original operation and result through another view; a second send must not spuriously settle it as interrupted. Induce retirement timeout and observe retry plus an unaffected sibling. Regression checks follow that witness. None of these runtime behaviors was exercised in P01.

## Open integration items for P05

- Join P02 subscription retirement and P03 transport admission/rebinding with the B01/B11 interfaces above; this fragment deliberately defines no fan-out or websocket recovery mechanism.
- Audit the chosen lane completion hook against all mobile-enabled routes: a request counted at ingress must finish exactly once even when rejected before its callback starts.
- Scope attachment qualification edits to client admission/reads; do not invalidate already accepted tools merely because their origin viewer closed.
- Preserve primary desktop persistence, shared explicit route mutations and existing browser/tool behavior while adding client navigation isolation. No human-only contradiction found; these are source-established construction gaps, not claims of delivered capability.
