package message

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type fixedPools struct {
	pool routing.Pool
	fail *routing.DecideError
}

// Decide stands in for the local decision model: a synthetic message that
// asks to think is level 3, anything else level 0.
func (f fixedPools) Decide(_ context.Context, state routing.DecisionState) (routing.Verdict, error) {
	if f.fail != nil {
		return routing.Verdict{}, f.fail
	}
	p := [routing.Levels]float64{0.7, 0.2, 0.05, 0.05}
	if strings.Contains(state.Text, "think") {
		p = [routing.Levels]float64{0.01, 0.04, 0.15, 0.8}
	}
	effort := "low"
	if strings.Contains(state.Text, "think") {
		effort = "high"
	}
	return routing.Verdict{Level: routing.ScoreLevel(p), Gate: routing.GateScore, WorkP: 1, P: p, Effort: effort, Model: routing.DecisionModel, Digest: routing.DecisionModelDigest}, nil
}

func (f fixedPools) Resolve(_ context.Context, choice seam.RouteModelIntent) (routing.Pool, error) {
	if choice.PoolID != f.pool.ID {
		return routing.Pool{}, &routing.RefError{Cause: "route_pool_missing", Message: "missing"}
	}
	return f.pool, nil
}

// noticeStore adds the two store seams a GUI-origin send reads and writes.
type noticeStore struct {
	*fakeStore
	seam.ConversationModelChoiceStore
	mu      sync.Mutex
	notices []seam.ConversationNotice
}

func (s *noticeStore) ReadConversationEffortOverride(context.Context, seam.SurfaceEndpoint, seam.OpaqueID) (string, error) {
	return "", nil
}
func (s *noticeStore) RecordConversationNotice(_ context.Context, _ seam.AttachmentCoordinate, n seam.ConversationNotice, _ seam.OpaqueID) (seam.ConversationNotice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notices = append(s.notices, n)
	return n, nil
}
func (s *noticeStore) ListConversationNotices(context.Context, seam.AttachmentCoordinate) ([]seam.ConversationNotice, error) {
	return nil, nil
}

type logLines struct {
	mu    sync.Mutex
	lines []string
}

func (l *logLines) Enabled(context.Context, slog.Level) bool { return true }
func (l *logLines) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(r.Level.String() + " " + r.Message)
	r.Attrs(func(a slog.Attr) bool { b.WriteString(" " + a.Key + "=" + a.Value.String()); return true })
	l.mu.Lock()
	l.lines = append(l.lines, b.String())
	l.mu.Unlock()
	return nil
}
func (l *logLines) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *logLines) WithGroup(string) slog.Handler      { return l }
func (l *logLines) has(parts ...string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, line := range l.lines {
		ok := true
		for _, p := range parts {
			ok = ok && strings.Contains(line, p)
		}
		if ok {
			return true
		}
	}
	return false
}

type poolRig struct {
	authority  *Authority
	store      *noticeStore
	logs       *logLines
	done       chan seam.OpaqueID
	dispatch   chan seam.DispatchRequest
	conv, head seam.OpaqueID
	pool       routing.Pool
}

func poolMember(account, model string, level int, effort string) routing.Member {
	return routing.Member{Level: routing.LevelPtr(level), Effort: effort, Route: seam.RouteModelIntent{AccountID: seam.OpaqueID(account),
		RouteInstanceID: seam.OpaqueID("route-" + account), RouteTypeID: "RT-ANTHROPIC-API-MESSAGES",
		CredentialReference: seam.CredentialReferenceID("cred-" + account), BillingLaneID: seam.OpaqueID("payer-" + account),
		VendorModelID: model, ExecutionMode: seam.ExecutionModeOrdinary}}
}

func effortCaps(levels ...string) *seam.ModelCapabilities {
	support := map[string]seam.ModelCapabilitySupport{}
	for _, l := range levels {
		support[l] = seam.ModelCapabilitySupport{}
	}
	return &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{Levels: support}}
}

// newPoolRig activates a runtime route only for the accounts in live.
func newPoolRig(t *testing.T, onFailure routing.FailureMode, live ...string) *poolRig {
	return newPoolRigDeciding(t, onFailure, nil, live...)
}

func newPoolRigDeciding(t *testing.T, onFailure routing.FailureMode, fail *routing.DecideError, live ...string) *poolRig {
	t.Helper()
	ctx := context.Background()
	rig := &poolRig{conv: seam.NewOpaqueID(), head: seam.NewOpaqueID(), logs: &logLines{},
		done: make(chan seam.OpaqueID, 8), dispatch: make(chan seam.DispatchRequest, 8)}
	rig.pool = routing.Pool{ID: "pool-1", Name: "fast-deep", OnFailure: onFailure, Members: []routing.Member{
		poolMember("a", "m-quick", 0, routing.EffortAuto),
		poolMember("b", "m-deep", 3, routing.EffortAuto)}}
	fake := newFakeStore()
	fake.seed(seam.Conversation{ConversationID: rig.conv, HeadID: rig.head, Generation: 1, StandingAgentID: seam.StandingAgentID})
	rig.store = &noticeStore{fakeStore: fake}
	runtime := providerruntime.New(providerruntime.Options{})
	t.Cleanup(runtime.Close)
	var resources []providerruntime.RouteResource
	var owners []providerruntime.ResourceOwner
	for _, acct := range live {
		m := rig.pool.Members[0].Route
		if acct == "b" {
			m = rig.pool.Members[1].Route
		}
		key := providerruntime.ResourceKey{RouteInstanceID: m.RouteInstanceID, Generation: 1}
		adapter := &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
			rig.dispatch <- req
			if err := sink.Emit(seam.StreamEvent{EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true}); err != nil {
				return seam.DispatchOutcome{}, err
			}
			return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, nil
		}}
		resources = append(resources, providerruntime.RouteResource{Key: key, AccountID: m.AccountID, RouteType: m.RouteTypeID,
			CredentialReference: m.CredentialReference, CredentialGeneration: 1,
			Credential:      fakeHandle{ref: m.CredentialReference, gen: 1},
			AdapterForModel: func(seam.BindingCoordinate) (seam.ProviderAdapter, error) { return adapter, nil }})
		owners = append(owners, providerruntime.ResourceOwner{Key: key, Close: func(context.Context) error { return nil }})
	}
	candidate, err := runtime.PrepareRoutes(1, nil, resources, owners)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Activate(ctx, 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}); err != nil {
		t.Fatal(err)
	}
	caps := map[seam.OpaqueID]*seam.ModelCapabilities{"a": effortCaps("low", "medium", "high"), "b": effortCaps("medium", "high")}
	rig.authority = New(Config{Runtime: runtime, Store: rig.store, Classifier: fakeClassifier{}, Logger: slog.New(rig.logs),
		ConfigRevision: seam.ConfigRevisionInt(1), OnTerminal: func(id seam.OpaqueID) { rig.done <- id },
		RoutePools: fixedPools{pool: rig.pool, fail: fail},
		ReadRouteModelChoice: func(_ context.Context, _ seam.ConfigRevision, in seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
			in.RouteGeneration, in.CredentialGeneration, in.ConfigurationRevision = 1, 1, 1
			return seam.RouteModelCoordinate{RouteModelIntent: in, Capabilities: caps[in.AccountID],
					ObservationProvenance: seam.RouteModelObservationUnavailable},
				seam.UsageBindingMetadata{VendorID: "anthropic", BillingLaneID: string(in.BillingLaneID), IntendedClass: "metered-api"}, nil
		}})
	t.Cleanup(rig.authority.Close)
	return rig
}

func (r *poolRig) send(t *testing.T, text string) seam.Accepted {
	t.Helper()
	cmd := newTestCommand(r.conv, r.head, 1)
	cmd.ModelBindingID, cmd.RouteModel = "", &seam.RouteModelIntent{PoolID: r.pool.ID}
	cmd.Input = seam.TextContent(text)
	cmd.Origin = &seam.AcceptedOrigin{Kind: "local-gui"}
	accepted, err := r.authority.Send(context.Background(), cmd, &fakeSink{})
	if err != nil {
		t.Fatal(err)
	}
	return accepted
}

func (r *poolRig) takeDispatch(t *testing.T) seam.DispatchRequest {
	t.Helper()
	select {
	case req := <-r.dispatch:
		waitTerminal(t, r.done)
		return req
	case <-time.After(5 * time.Second):
		t.Fatal("no provider request")
		return seam.DispatchRequest{}
	}
}

func TestPoolDispatchCarriesChosenMemberAccountAndEffort(t *testing.T) {
	rig := newPoolRig(t, "", "a", "b")
	accepted := rig.send(t, "hi")
	if accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("short message not accepted: %+v", accepted)
	}
	req := rig.takeDispatch(t)
	// The decider judged "low"; a chat message at level 0 runs at medium (routing.ChatEffort).
	if req.Binding.AccountID != "a" || req.Binding.VendorModelID != "m-quick" || req.ReasoningEffort != "medium" {
		t.Fatalf("quick member did not reach the provider request: binding=%+v effort=%q", req.Binding, req.ReasoningEffort)
	}
	accepted = rig.send(t, "think about this")
	req = rig.takeDispatch(t)
	// Capable asks for "high", which member b advertises; account and model follow the member.
	if req.Binding.AccountID != "b" || req.Binding.VendorModelID != "m-deep" || req.ReasoningEffort != "high" {
		t.Fatalf("deep member did not reach the provider request: binding=%+v effort=%q", req.Binding, req.ReasoningEffort)
	}
	if !rig.logs.has("routing.choice", "decision_point=route_choice", "decider=ollama-systemone", "level=3", "p3=0.8",
		"rule="+routing.DecisionRule, "gate=score", "question_version="+routing.QuestionVersion, "pool=fast-deep", "member=m-deep") || rig.logs.has("think about") {
		t.Fatalf("missing routing.choice receipt: %v", rig.logs.lines)
	}
	if !rig.logs.has("route label", "label=fast-deep -> m-deep, high") {
		t.Fatalf("missing route label: %v", rig.logs.lines)
	}
	rig.store.mu.Lock()
	defer rig.store.mu.Unlock()
	if len(rig.store.notices) < 2 || rig.store.notices[1].Message != "fast-deep -> m-deep, high" {
		t.Fatalf("route label was not put in the transcript: %+v", rig.store.notices)
	}
}

func TestPoolMemberThatCannotRunFailsTheTurnByDefault(t *testing.T) {
	rig := newPoolRig(t, "", "b") // member a (the quick pick) has no live route: signed out
	accepted := rig.send(t, "hi")
	if accepted.State != seam.AcceptanceRejected {
		t.Fatalf("turn was not failed: %+v", accepted)
	}
	select {
	case req := <-rig.dispatch:
		t.Fatalf("a member ran after the chosen one failed: %+v", req.Binding)
	case <-time.After(100 * time.Millisecond):
	}
	if !rig.logs.has("member cannot run", "pool=fast-deep", "member_index=0", "fallback_enabled=false") {
		t.Fatalf("missing member-failure receipt: %v", rig.logs.lines)
	}
	// A signed-out member asks for operator attention, so its refusal is a
	// WARN every log floor writes, not routine INFO.
	if !rig.logs.has("WARN unit.end", "unit_kind=message.turn", "outcome=refused", "operator_actionable=true", "refusal_stage=validation") {
		t.Fatalf("rejection not logged: %v", rig.logs.lines)
	}
}

func TestPoolOptInFallbackTriesNextMemberAndReportsIt(t *testing.T) {
	rig := newPoolRig(t, routing.OnFailureNext, "b")
	accepted := rig.send(t, "hi")
	if accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("fallback turn not accepted: %+v", accepted)
	}
	req := rig.takeDispatch(t)
	if req.Binding.AccountID != "b" || req.Binding.VendorModelID != "m-deep" {
		t.Fatalf("fallback did not reach member b: %+v", req.Binding)
	}
	if !rig.logs.has("WARN", "fallback activated", "receipt=true", "from_member=0", "to_member=1", "to_account_id=b") {
		t.Fatalf("missing fallback WARN receipt: %v", rig.logs.lines)
	}
	rig.store.mu.Lock()
	defer rig.store.mu.Unlock()
	var fallback string
	for _, n := range rig.store.notices {
		if n.Code == noticePoolFallback {
			fallback = n.Message
		}
	}
	if !strings.Contains(fallback, "member 1") || !strings.Contains(fallback, "using member 2") {
		t.Fatalf("fallback notice missing or unclear: %q", fallback)
	}
}

func TestPoolFallbackWithNoRunnableMemberFailsNamingTheLast(t *testing.T) {
	rig := newPoolRig(t, routing.OnFailureNext)
	accepted := rig.send(t, "hi")
	if accepted.State != seam.AcceptanceRejected {
		t.Fatalf("expected rejection: %+v", accepted)
	}
	if !rig.logs.has("fallback activated") || !rig.logs.has("member cannot run", "member_index=1") {
		t.Fatalf("both members should be reported: %v", rig.logs.lines)
	}
}
