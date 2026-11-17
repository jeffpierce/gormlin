# P02 — shared state invalidation fan-out (B02 contract)

Work class E: source-backed proposal only. Consumer: P05, then B02 construction. No running capability was exercised and no implementation is included.

## Evidence and checkout

Inspected clean worker branch `gormlin/9156ef12db1201cffc41008f528cd877/P02-21bb7639-a1` at `80f1d4108a5d3b16de401b805d6bcd7cd4c57d62`. Supplied base `364948d140d5b30ecf51db25660a9a3c083fc780` is its parent; the intervening commit changes DAG/skills limits, not this seam. Worker checkout has no CLAUDE.md/AGENTS.md; read the main checkout's `C:/Users/jeffr/projects/gormlin/CLAUDE.md` read-only. Current executable contracts below are authoritative; no endpoint identity design is proposed here.

- `internal/bridge/startup_session.go:Publish` currently calls `SetStateChangeSink(s.router.StateChanges())` for every `Deps.StateSources`. A second independent Publish can replace the first client's registration.
- `internal/conversation/state_push.go` has a process-global atomic sink. `internal/alerts/state_push.go` replaces a per-store atomic sink. `internal/jobfiles/state_push.go` already fans root changes across store registrations, but each store still has one replaceable sink: retain that existing capability; do not add mobile stores or register every store alias with the new hub.
- `cmd/gormlin/state_sources.go:configStateSource.SetStateChangeSink` calls `Authority.Subscribe` and discards its unsubscribe result. Repeated registration accumulates callbacks rather than replacing one. `internal/config/revision.go:Subscribe` returns idempotent removal.
- The assembled source list is built in `cmd/gormlin/window_normal_bridge.go:bridgeDeps/stateSources/providerAdmin` and `window_normal_providers.go`. It includes conversation, questions, alerts, jobs home, usage, diagnostics, config, artifacts, optional WebMCP, pools, heartbeat, Palace index, local models, imports, identity, picker, computer use, and provider admin/install sources. Reuse this list; do not recreate it per mobile client.
- `internal/seam/state_changed.go` defines nonblocking `StateChangeSink.Changed`, existing topics, scopes, and `gormlin.state.changed.v1`. `internal/bridge/state_push.go` coalesces by `(topic,scope)` for 100 ms, retains the last received revision (not numeric max), and bounds only sequence history to 4096. Pending keys are currently unbounded.
- `state_push_delivery.go` owns one posting worker, retries from 250 ms to 5 s, preserves newer pending revisions, and stops on `io.ErrClosedPipe`. `router_state_lifetime.go` fences admission then joins admitted post bodies. Successful PostToPage is transport acceptance, not renderer acknowledgment.
- `internal/onboardinglocal/state_delivery_worker.go:deliverState` dynamically probes `TryChanged(StateTopic,string,int64) bool`; false retains the exact scope for retry. Preserve this optional interface on the replacement authority sink.
- `frontend/src/bridge/stateTopic.ts` rereads on each invalidation/gap, has no polling timer, and performs initial reads on mounted views. Existing topic-specific scope matching does NOT provide a universal wildcard resync. Do not invent one.

## Exact proposed B02 interface

Add `internal/bridge/state_fanout.go` (split lifecycle helpers if necessary to keep files <=300 lines). Symbols below are proposed, not existing:

```go
// Package bridge; log/slog and internal/seam imports.
type StateFanout struct { /* private membership + lifecycle */ }
type StateSubscription struct { /* private publisher + retirement */ }
type StateSubscriptionOptions struct {
    PendingLimit int // 0 preserves desktop policy; mobile must use StateMobilePendingLimit
}
const StateMobilePendingLimit = 4096

func NewStateFanout(log *slog.Logger) *StateFanout
func (f *StateFanout) BindSources(sources []StateSource) error
func (f *StateFanout) Changed(topic seam.StateTopic, scope string, revision int64)
func (f *StateFanout) TryChanged(topic seam.StateTopic, scope string, revision int64) bool
func (f *StateFanout) Subscribe(r *Router, options StateSubscriptionOptions) (*StateSubscription, error)
func (f *StateFanout) Close()
func (s *StateSubscription) Stop() // fence and remove; no wait for I/O
func (s *StateSubscription) Close() // Stop then join existing publisher body
func (s *StateSubscription) Done() <-chan struct{} // closed at retirement, NOT proof body joined
func (s *StateSubscription) Err() error // stable first retirement cause; nil for explicit normal Stop
```

Export errors `ErrStateFanoutClosed`, `ErrStateSourcesAlreadyBound`, `ErrStateSubscriberDuplicate`, `ErrStateSubscriberClosed`, `ErrStateSubscriberOptions`, and `ErrStateSubscriberOverflow` for `errors.Is`. Reject nil router, negative limit, already stopped publisher, or a second active subscription for the same router. Nil router uses `ErrStateSubscriberOptions`. Binding twice is refused even if the list is identical; no generic source identity/dedup machinery is needed. Composition supplies the canonical list once. Bind is all-or-nothing with respect to validation of nil source entries; setters themselves have no error return. Construction must not imply a setter acknowledgment it cannot obtain.

`Subscribe` reuses the router's existing `statePublisher`, materialized through `Router.StateChanges()`; it creates no second publisher/queue per router. Subscribe/Stop/Close are race-safe. Stop removes membership and fences publisher admission; a fan-out snapshot taken before removal can only encounter a stopped publisher after Stop returns. An already admitted PostToPage may finish; Close joins it. Repeated removal/close is harmless. Subscribe never replays historical events; establish the subscription before the client's initial authoritative reads. Reconnection uses a fresh router/subscription and rereads mounted views.

`TryChanged` returns true iff at least one currently live publisher accepted the invalidation; false when closed, no subscribers exist, or all refuse. `Changed` delegates and has no failure effect on the authority commit. This is admission only: subscribers may later retire. It preserves onboarding's retained-notification behavior without creating a durable event journal or claiming every client saw a change. Each live subscriber is offered every source invalidation, independent of another's refusal. Per-client publishers retain independent sequences; revision remains the authority marker. No navigation state enters the hub.

Only known bridge publishers are callable from fan-out: do not accept arbitrary blocking subscriber callbacks. Snapshot membership under a short lock; release it before publisher admission. No I/O, waiting for workers, source setters, or logging under membership/publisher locks. Never synchronously log from Changed/TryChanged on an authority commit stack: diagnostics can themselves emit invalidations. Record terminal cause under lock and emit its receipt from owned retirement/delivery work after release/removal, once, preventing recursive diagnostics floods. No goroutine per event.

## Bounded mobile slow-consumer policy

Extend the existing `statePublisher` admission/delivery internals in `state_push.go` and `state_push_delivery.go`, not a parallel state protocol. For mobile subscriptions, count distinct keys across pending AND detached in-flight batch together; union cardinality must remain <=4096. A repeated key coalesces to its latest received revision; it does not consume another slot. A new distinct key beyond that bound retires only that subscriber with `ErrStateSubscriberOverflow`, closes Done, removes membership, and fences further admission. Do not silently evict an invalidation, pretend it was delivered, or use `"*"` to cover arbitrary topics. A batch being posted is owned until that post returns; queued remainder can retire with the page. Keep existing 4096 sequence-history cap separate.

Mobile transport composition must watch Done and retire/close its output transport, present disconnection through the existing connection state, and on reconnect remount/resubscribe and perform initial reads. Err conveys the causal slow-consumer failure to that transport owner. A transport needs bounded outbound buffering plus a finite write deadline/cancellable close that unblocks PostToPage; B02 cannot guarantee join time through the current context-free PageChannel interface alone. No unbounded transport queue may hide backpressure. Transport implementation/deadline selection belongs to P05's transport consumer, not this fragment.

Retain existing retry/backoff for transient transport failures below the bound, and permanent retirement for io.ErrClosedPipe. A blocked post uses only this subscriber's one worker; other subscribers and authority commits continue. With no clients, the hub keeps no replay backlog; authoritative reads reconstruct state. A disconnect stops notification delivery only: never cancel accepted operations, shared lanes, providers, Jobs, or conversation owners.

## Registration ownership and composition impact

Exactly one host normal-composition owner constructs and binds the fan-out after the final source list is complete. `BindSources` is the only production place that calls the source setters, passing the same fan-out to each. It is not called by client connect/reconnect. Store the fan-out on host-owned `windowNormal` in `cmd/gormlin/window_normal_state.go`; host lifetime, not the mobile connection, owns it.

- `cmd/gormlin/window_startup.go`, immediately before `w.gate.Publish(normal.deps)`: create/bind once under the existing normal publication lifecycle, retain it for shutdown, and put it in new `bridge.Deps.StateFanout *StateFanout`. Account for startup retry using the retained object rather than binding again.
- `internal/bridge/router_deps.go`: add that field; retain `StateSources` as the composition input list. `StartupSession.Publish` removes its setter loop and subscribes its router through the supplied shared fan-out (desktop options zero). Retain the subscription on StartupSession and stop/close it in the existing final retirement route. Preserve reversible close/Stay behavior. Production publication without the composed fan-out must fail visibly, not silently lose state. Update direct construction callers/fixtures as necessary; do not add a legacy production registration fallback.
- Mobile composition uses the same fan-out with `PendingLimit: StateMobilePendingLimit` and its own router; it never binds sources or reconstructs authorities. Whether it uses Attach or StartupSession is for P05; if StartupSession is reused, pass its subscription options explicitly (proposed `Deps.StateSubscriptionOptions`) so it cannot silently get desktop's unbounded setting. Attach itself does not currently register sources or subscribe, so its caller must call Subscribe explicitly.
- `cmd/gormlin/state_sources.go`: make the config adapter a retained pointer with the unsubscribe closure and idempotent Close. Use that one adapter in `window_normal_bridge.go`; release it at host shutdown, not client removal. Do not change generic StateSource.SetStateChangeSink's signature or call SetStateChangeSink(nil) as universal teardown: adapters have differing semantics.
- Host shutdown stops source producers/config subscription while hub is still available where shutdown notifications require it, then closes hub subscriptions and joins publishers before destroying transports. Mobile disconnect only stops its subscription and unblocks its transport before joining. Do not route mobile disconnect through whole-host StartupSession/lanes shutdown.

B02 owns the new fan-out and bounded publisher mechanism; P05 assigns one integration owner for existing composition/lifecycle files. Actual final teardown is `cmd/gormlin/window_shutdown.go:shutdownOwners` (currently retires shell, closes the gate, drains lanes, then calls `windowNormal.closeOwners` in `window_normal_cleanup.go`). Integrate hub/config disposal there, including partial composition, without moving accepted-work cancellation onto client teardown. Existing source authorities, StateChangeSink/StateChanged/PageChannel public signatures, topic vocabulary, generated TS, and React subscriber wire API need no change. Browser-specific authority sources stay registered for desktop; deciding mobile capabilities/mounting remains outside this contract, as do endpoints and identity.

## Required observations for later capability work

Ship diagnostics on the route: once-only subscribe/remove/retire receipts with local subscription handle, cause, pending/in-flight key counts, limit, and subscriber count; preserve existing post/retry/recovery receipts and identify the subscriber in them. Local handles are diagnostic correlation only, not endpoint identities. Keep causes in logs and plain connection status in the UI. Registration receipt records source count and one-time bind outcome.

P05 must arrange a real assembled replay: desktop plus two mobile clients independently reading shared conversation/Jobs state; change authority state and observe refresh in all; stall one mobile writer, induce distinct-key overflow, observe typed retirement and reconnect resync while desktop/other mobile still refresh; disconnect during accepted work and observe backend completion. Race removal with invalidations and verify no new posts admitted after Stop, with final joined receipt after in-flight return. Capture targeted regression coverage only after those observations. None of these runtime results is claimed by this evidence task.

Unresolved integration items for P05: select transport's bounded queue/write cancellation and reconnect handling; place host-owned hub/config cleanup in actual final shutdown; reconcile mobile router options with other contract fragments. No human-only contradiction found; base drift is identified above and does not change the inspected state seam.
