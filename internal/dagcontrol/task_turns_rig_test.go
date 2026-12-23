package dagcontrol_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/continuationpolicy"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/dagcontrol"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolsdag "github.com/jeffpierce/gormlin/internal/tools/dag"
	"github.com/jeffpierce/gormlin/internal/tools/taskcomplete"
	"github.com/jeffpierce/gormlin/internal/workexecution"
)

// turnRig runs Jobs workers through the real conversation store, DAG store,
// message authority, tool registry, work executor and DAG service. Only the
// provider is scripted.
type turnRig struct {
	t             testing.TB
	ctx           context.Context
	root          string
	mode          seam.ExecutionMode
	homes         *homes.Homes
	conversations *conversation.Store
	configuration *config.Authority
	store         *dag.Store
	service       *dagcontrol.Service
	messages      *message.Authority
	executor      *workexecution.Executor
	endpoint      seam.SurfaceEndpoint
	parent        seam.AttachmentCoordinate
	head          seam.ConversationCoordinate
	route         *seam.RouteModelCoordinate
	provider      *scriptedProvider
	log           *slog.Logger
	logs          *rigLog
	turns         seam.TaskTurnOwner // what the executor asks; the DAG store unless a test wraps it
}

type rigLog struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (l *rigLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if strings.Contains(string(p), "DAG run agent projection selected") {
		return len(p), nil // one per poll of this test
	}
	return l.buf.Write(p)
}

func (l *rigLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// reply is what the scripted model answers one request with.
type reply struct {
	text  string
	calls []seam.ToolCall
	fail  *seam.TypedError
	// wait blocks the request until it is closed or the turn is stopped.
	wait chan struct{}
}

func call(name, args string) seam.ToolCall {
	return seam.ToolCall{ID: seam.NewOpaqueID(), Name: name, Arguments: json.RawMessage(args)}
}

func complete(report string) seam.ToolCall {
	raw, _ := json.Marshal(map[string]string{"report": report})
	return call(seam.TaskCompleteTool, string(raw))
}

// turnSeen is one worker turn as the provider saw it.
type turnSeen struct {
	key          string // the task the conversation works on
	conversation seam.OpaqueID
	input        string
	origin       *seam.AcceptedOrigin
	tools        []string
	model        string
	session      string // the native thread the turn went to
}

type scriptedProvider struct {
	mu     sync.Mutex
	native bool
	script map[string][]reply // task key -> one reply per request, in order
	keys   map[seam.OpaqueID]string
	turns  []turnSeen
	last   map[seam.OpaqueID]seam.OpaqueID // conversation -> message of its running turn
	onTurn func(turnSeen)
}

func (p *scriptedProvider) BindingID() seam.OpaqueID { return "" }

func (p *scriptedProvider) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	conversation := req.Command.ConversationID
	input := ""
	for _, b := range req.Command.Input.Blocks {
		input += b.Text
	}
	p.mu.Lock()
	key, known := p.keys[conversation]
	if !known {
		for name := range p.script {
			if strings.Contains(input, "BRIEF "+name+".") {
				key = name
			}
		}
		p.keys[conversation] = key
	}
	var seen *turnSeen
	if p.last[conversation] != req.Command.MessageID {
		p.last[conversation] = req.Command.MessageID
		turn := turnSeen{key: key, conversation: conversation, input: input, origin: req.Command.Origin, model: req.Binding.VendorModelID}
		if req.HostTools != nil {
			for _, def := range req.HostTools.Definitions {
				turn.tools = append(turn.tools, def.Name)
			}
		}
		if c := req.Continuation; c != nil && c.Decision.Mode == seam.ContinuationResume && c.Decision.Session != nil {
			turn.session = c.Decision.Session.ProviderSessionID
		}
		p.turns = append(p.turns, turn)
		seen = &turn
	}
	next := reply{text: "nothing scripted"}
	if queue := p.script[key]; len(queue) > 0 {
		next, p.script[key] = queue[0], queue[1:]
	}
	onTurn := p.onTurn
	p.mu.Unlock()
	if seen != nil && onTurn != nil {
		onTurn(*seen)
	}
	if next.wait != nil {
		select {
		case <-next.wait:
		case <-ctx.Done():
			return seam.DispatchOutcome{}, ctx.Err()
		}
	}
	if next.fail != nil {
		return seam.DispatchOutcome{Failure: next.fail}, *next.fail
	}
	sequence := int64(0)
	emit := func(ev seam.StreamEvent) error {
		ev.Sequence, ev.MessageID = sequence, req.Command.MessageID
		sequence++
		return sink.Emit(ev)
	}
	out := seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, StopReason: seam.StopReasonEndTurn}
	if p.native {
		session := seam.ProviderSession{ProviderSessionID: "thread-" + string(seam.NewOpaqueID()), ProviderTurnID: string(req.Command.MessageID)}
		if c := req.Continuation; c.Decision.Mode == seam.ContinuationResume && c.Decision.Session != nil {
			session.ProviderSessionID = c.Decision.Session.ProviderSessionID
		}
		standing := req.Continuation.StandingInstructions
		session.StandingInstructions = &standing
		if err := req.Continuation.BeforeTurn(ctx, req.Continuation.Decision, session); err != nil {
			return out, err
		}
		if err := req.Continuation.ObserveTurn(ctx, session); err != nil {
			return out, err
		}
		decision := req.Continuation.Decision
		out.Continuation, out.ProviderSession = &decision, &session
		// A native agent runs the host's tools itself and ends its own turn.
		for _, c := range next.calls {
			c := c
			if err := emit(seam.StreamEvent{EventType: seam.StreamToolStarted, ToolEvent: &seam.ToolStreamPayload{ToolCallID: c.ID, Name: c.Name, Arguments: c.Arguments},
				Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &c}}}}); err != nil {
				return out, err
			}
			result, err := req.HostTools.Execute(ctx, c)
			if err != nil {
				return out, err
			}
			if err := emit(seam.StreamEvent{EventType: seam.StreamToolCompleted, ToolEvent: &seam.ToolStreamPayload{ToolCallID: c.ID, Result: &result},
				Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: &result}}}}); err != nil {
				return out, err
			}
		}
		if next.text != "" {
			item, phase := "item-"+string(req.Command.MessageID), "final_answer"
			block := seam.ContentBlock{Type: seam.ContentBlockText, Text: next.text}
			if err := emit(seam.StreamEvent{EventType: seam.StreamContentDelta, ProviderItemID: &item, ProviderPhase: &phase, Delta: &seam.Content{Blocks: []seam.ContentBlock{block}}}); err != nil {
				return out, err
			}
			out.FinalAssistantReport = &seam.AssistantReportReference{Kind: seam.AssistantReportProviderItems, ProviderItemIDs: []string{item}}
		}
	} else {
		if next.text != "" {
			if err := emit(seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: next.text}}}}); err != nil {
				return out, err
			}
		}
		if len(next.calls) > 0 {
			out.StopReason, out.ToolCalls = seam.StopReasonToolUse, next.calls
		}
	}
	return out, emit(seam.StreamEvent{EventType: seam.StreamMessageCompleted, Terminal: true})
}

// nativeProvider is the scripted provider as a native agent route with its own home.
type nativeProvider struct{ *scriptedProvider }

func (nativeProvider) NativeHomeAffinity() seam.NativeHomeAffinity {
	home, _ := seam.NewCodexAccountHomeAffinity("account")
	return home
}

func (p *scriptedProvider) seen(key string) []turnSeen {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []turnSeen
	for _, turn := range p.turns {
		if turn.key == key {
			out = append(out, turn)
		}
	}
	return out
}

type rigCredential struct{}

func (rigCredential) ReferenceID() seam.CredentialReferenceID { return "credential" }
func (rigCredential) Generation() int64                       { return 7 }
func (rigCredential) AuthClass() seam.AuthClass               { return seam.AuthClassAPIKey }

// nativeRigCredential is a captured subscription sign-in as the native route needs one; nothing of it is ever applied.
type nativeRigCredential struct{ seam.CodexProtocolCredential }

func (nativeRigCredential) ReferenceID() seam.CredentialReferenceID { return "credential" }
func (nativeRigCredential) Generation() int64                       { return 7 }
func (nativeRigCredential) AuthClass() seam.AuthClass               { return seam.AuthClassSubscriptionOAuth }
func (nativeRigCredential) SourceIdentity() string                  { return "synthetic-account" }

type rigUsage struct{}

func (rigUsage) BeginAttempt(context.Context, seam.UsageAttribution) error           { return nil }
func (rigUsage) MarkEffect(context.Context, seam.OpaqueID, seam.UsageEffect) error   { return nil }
func (rigUsage) Observe(context.Context, seam.OpaqueID, seam.UsageObservation) error { return nil }
func (rigUsage) FinishAttempt(context.Context, seam.OpaqueID, seam.UsageAttemptResult) error {
	return nil
}

type rigClassifier struct{}

func (rigClassifier) DecideContinuation(ctx context.Context, ev seam.ContinuationEvidence) (seam.ContinuationDecision, *seam.TypedError) {
	return continuationpolicy.Decide(ctx, ev) // the product's own policy decides whether a native thread is resumed
}

func (rigClassifier) Classify(_ context.Context, ev seam.ClassificationEvidence) seam.TypedError {
	code := seam.CodeProviderRejected
	if ev.Outcome == seam.OutcomeCancelled {
		code = seam.CodeCancelled
	}
	return seam.TypedError{Code: code, Phase: ev.Phase, Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, Message: "scripted " + string(ev.Outcome)}
}

type rigOption func(*turnRig)

func nativeWorkers(r *turnRig) { r.mode = seam.ExecutionModeNativeAgent }

func openTurnRig(t testing.TB, root string, script map[string][]reply, options ...rigOption) *turnRig {
	t.Helper()
	r := &turnRig{t: t, ctx: context.Background(), root: root, mode: seam.ExecutionModeOrdinary, logs: &rigLog{},
		provider: &scriptedProvider{script: script, keys: map[seam.OpaqueID]string{}, last: map[seam.OpaqueID]seam.OpaqueID{}}}
	for _, option := range options {
		option(r)
	}
	r.provider.native = r.mode == seam.ExecutionModeNativeAgent
	r.log = slog.New(slog.NewTextHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	fatal := func(err error) {
		if err != nil {
			t.Helper()
			t.Fatal(err)
		}
	}
	var err error
	r.homes, err = homes.Open(root, r.log)
	fatal(err)
	t.Cleanup(func() {
		_ = r.homes.Jobs.FlushActiveSet(10 * time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = r.homes.CloseWithin(ctx)
	})
	routeType := providerconfig.RouteTypeAnthropicAPIMessages
	if r.provider.native {
		routeType = providerconfig.RouteTypeOpenAISubscriptionAppServer
	}
	desc, ok := providerconfig.DefaultRegistry().Lookup(routeType)
	if !ok {
		t.Fatal("route descriptor unavailable")
	}
	seed := config.Defaults().WithDataRoot(root)
	seed.Providers = &config.ProviderState{RouteGenerations: map[string]int{"route": 4}, Desired: providerconfig.Desired{
		SchemaVersion: providerconfig.SchemaVersion,
		Vendors:       []providerconfig.Vendor{{ID: desc.VendorID, Label: "fixture", Enabled: true}},
		Accounts:      []providerconfig.Account{{ID: "account", VendorID: desc.VendorID, Label: "fixture", Enabled: true}},
		BillingLanes:  []providerconfig.BillingLane{{ID: "payer", IntendedClass: desc.IntendedBillingClass}},
		Credentials:   []providerconfig.CredentialReference{{ID: "credential", AccountID: "account", SourceID: "source", Enabled: true, Uses: []providerconfig.CredentialUse{{RouteID: "route", Modes: []seam.ExecutionMode{r.mode}, ExpectedCredentialClass: desc.CredentialClass}}}},
		Routes:        []providerconfig.Route{{ID: "route", AccountID: "account", TypeID: desc.ID, CredentialID: "credential", BillingLaneID: "payer", Modes: []seam.ExecutionMode{r.mode}, Enabled: true}},
	}}
	r.configuration, err = config.OpenAuthorityWithOptions(r.ctx, r.homes, seed, config.InitialSeedOptions{}, r.log)
	fatal(err)
	t.Cleanup(r.configuration.Close)
	revision := r.configuration.Current().Revision
	r.route = &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: seam.OpaqueID(desc.ID), RouteGeneration: 4,
		CredentialReference: "credential", CredentialGeneration: 7, ConfigurationRevision: revision, BillingLaneID: "payer", VendorModelID: "fixture-model", ExecutionMode: r.mode}, ObservationAt: time.Now().UTC()}
	r.conversations = conversation.NewStore(r.homes, r.log)
	fatal(r.conversations.EnableTranscriptFiles(filepath.Join(root, "transcripts")))
	r.endpoint, err = r.conversations.OpenEndpoint(r.ctx, seam.NewOpaqueID())
	fatal(err)
	r.conversations.SetCurrentEndpoint(r.endpoint)
	r.conversations.SetStandingAgentAuthority(r.configuration)
	r.store, err = dag.NewStore(dag.StoreConfig{Homes: r.homes, Conversations: r.conversations, Configuration: r.configuration, Logger: r.log,
		WorkerWaiting: func(op seam.OpaqueID, call string) bool {
			return r.messages != nil && r.messages.IsOperatorWaiting(op, call)
		}})
	fatal(err)
	r.conversations.SetTaskTurnOwner(r.store)
	r.conversations.SetDAGWorkerTargetQualifier(r.store.QualifyWorkerTarget)
	switch held := r.turns.(type) {
	case nil:
		r.turns = r.store
	case *heldTurns:
		held.inner = r.store
	}
	r.startMessages(revision, desc)
	r.service, err = dagcontrol.New(r.ctx, dagcontrol.Config{Store: r.store, Conversations: r.conversations, Messages: r.messages, Logger: r.log,
		MessageRegistryReady: func() bool { return true }, RunChanges: r.homes.Jobs.ObserveChanges})
	fatal(err)
	t.Cleanup(r.service.Close)
	r.executor, err = workexecution.New(r.ctx, workexecution.Config{Store: r.conversations, Messages: r.messages, Endpoint: r.endpoint, ReadConfig: r.configuration.Read, Logger: r.log, TaskTurns: r.turns,
		OpenProducer: func(ctx, lifetime context.Context, wanted seam.WorkProducerIdentity) (*conversation.WorkProducer, error) {
			producer, _, err := r.store.OpenWorkProducer(ctx, lifetime, wanted.ResourceID)
			return producer, err
		}})
	fatal(err)
	t.Cleanup(r.executor.Close)
	return r
}

func (r *turnRig) startMessages(revision uint64, desc providerconfig.RouteTypeDescriptor) {
	t := r.t
	runtime := providerruntime.New(providerruntime.Options{})
	t.Cleanup(runtime.Close)
	var credential seam.CredentialHandle = rigCredential{}
	if r.provider.native {
		credential = nativeRigCredential{}
	}
	key := providerruntime.ResourceKey{RouteInstanceID: "route", Generation: 4}
	candidate, err := runtime.PrepareRoutes(revision, nil, []providerruntime.RouteResource{{Key: key, AccountID: "account", RouteType: seam.OpaqueID(desc.ID), CredentialReference: "credential", CredentialGeneration: 7,
		Credential: credential, AdapterForModel: func(seam.BindingCoordinate) (seam.ProviderAdapter, error) {
			if r.provider.native {
				return nativeProvider{r.provider}, nil
			}
			return r.provider, nil
		}}},
		[]providerruntime.ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Activate(r.ctx, 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}); err != nil {
		t.Fatal(err)
	}
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "web_search", Description: "test tool", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, tools.ToolCall) (string, error) {
		return "probed", nil
	})
	registry.RegisterJobsWorkerTool(taskcomplete.Definition(), taskcomplete.Handler(r.store))
	registry.RegisterRich(toolsdag.Definition(), toolsdag.Handler(toolsdag.Config{Lifetime: r.ctx, Store: r.conversations, Control: r.store, Endpoint: r.endpoint, ReadConfig: r.configuration.Read, Reports: r.store}))
	r.messages = message.New(message.Config{Runtime: runtime, Store: r.conversations, Journal: r.conversations, LiveControls: r.conversations, UsageStore: rigUsage{}, Classifier: rigClassifier{}, Tools: registry, Logger: r.log,
		ConfigRevision: seam.ConfigRevisionInt(int64(revision)),
		ReadAdmissionConfig: func(context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
			return seam.ConfigRevisionInt(int64(revision)), seam.GeneralSettings{DefaultPermissionTier: seam.PermissionTierPlan, WorkspaceRoot: r.root}, nil
		},
		ReadRouteModelChoice: func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
			metadata, err := config.RouteModelMetadata(r.configuration.Current().Config, r.route.RouteModelIntent)
			if err != nil {
				t.Error(err)
			}
			return *r.route, metadata, nil
		}})
	t.Cleanup(r.messages.Close)
}

// submit starts a run. Each task's brief names its key, which is how the
// scripted provider knows whose turn it answers.
func (r *turnRig) submit(tasks ...seam.DAGTaskSpec) seam.OpaqueID {
	r.t.Helper()
	created, err := r.conversations.NewConversation(r.ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: r.endpoint}})
	if err != nil {
		r.t.Fatal(err)
	}
	r.parent = seam.AttachmentCoordinate{Endpoint: r.endpoint, AttachmentID: created.Attachment.AttachmentID, AttachmentRevision: created.Attachment.Revision, ConversationID: created.Conversation.ConversationID}
	for i := range tasks {
		tasks[i].Title, tasks[i].StandingAgentID, tasks[i].RouteModel = "Task "+tasks[i].Key, seam.StandingAgentID, r.route
		tasks[i].Instructions = "BRIEF " + tasks[i].Key + ". Do the work."
	}
	run, err := r.store.CreateDAG(r.ctx, seam.DAGCreateCommand{AttachmentCoordinate: r.parent, CommandID: seam.NewOpaqueID(), ExpectedHeadID: created.Conversation.HeadID,
		ExpectedGeneration: created.Conversation.Generation, ExpectedConfigRevision: r.configuration.Current().Revision, ParentRouteModel: r.route,
		Definition: seam.DAGDefinition{Title: "turn fixture", Tasks: tasks}})
	if err != nil {
		r.t.Fatal(err)
	}
	return run.RunID
}

func (r *turnRig) run(id seam.OpaqueID) seam.DAGRunSnapshot {
	r.t.Helper()
	snapshot, err := r.store.QueryDAG(r.ctx, seam.DAGQuery{RunID: id})
	if err != nil || snapshot.Run == nil {
		r.t.Fatalf("read run: %v", err)
	}
	return *snapshot.Run
}

func (r *turnRig) task(id seam.OpaqueID, key string) seam.DAGTaskSnapshot {
	r.t.Helper()
	for _, t := range r.run(id).Tasks {
		if t.Spec.Key == key {
			return t
		}
	}
	r.t.Fatalf("no task %s", key)
	return seam.DAGTaskSnapshot{}
}

// until waits for a condition on real state; it fails with the log's tail.
func (r *turnRig) until(what string, done func() bool) {
	r.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			log := r.logs.String()
			if path := os.Getenv("GORMLIN_TASK_TURN_LOG"); path != "" {
				_ = os.WriteFile(path, []byte(log), 0o600)
			}
			var notable []string
			for _, line := range strings.Split(log, "\n") {
				if strings.Contains(line, "level=WARN") || strings.Contains(line, "level=ERROR") {
					notable = append(notable, line)
				}
			}
			r.t.Fatalf("%s did not happen\n%s", what, strings.Join(notable[max(0, len(notable)-10):], "\n"))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (r *turnRig) untilState(id seam.OpaqueID, key string, state seam.DAGTaskState) seam.DAGTaskSnapshot {
	r.t.Helper()
	r.until(fmt.Sprintf("task %s %s", key, state), func() bool { return r.task(id, key).State == state })
	return r.task(id, key)
}

// wakes are the child results waiting for or delivered to the run's parent.
func (r *turnRig) wakes() []string {
	var out []string
	for _, line := range strings.Split(r.logs.String(), "\n") {
		if strings.Contains(line, "msg=conversation.child.result_published") {
			out = append(out, line)
		}
	}
	return out
}

// parentText is everything the parent conversation was sent.
func (r *turnRig) parentText() string {
	var out strings.Builder
	for _, turn := range r.provider.seen("") {
		if turn.conversation == r.parent.ConversationID {
			out.WriteString(turn.input)
		}
	}
	return out.String()
}

func TestMain(m *testing.M) {
	if root := os.Getenv(restartRoot); root != "" {
		stopDuringTask(root)
	}
	os.Exit(m.Run())
}
