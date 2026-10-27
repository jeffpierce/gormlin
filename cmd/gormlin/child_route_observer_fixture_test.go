package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolschild "github.com/jeffpierce/gormlin/internal/tools/child"
)

type childObserverCredential struct{}

func (childObserverCredential) ReferenceID() seam.CredentialReferenceID { return "observer-credential" }
func (childObserverCredential) Generation() int64                       { return 5 }
func (childObserverCredential) AuthClass() seam.AuthClass               { return seam.AuthClassAPIKey }

type childRouteObserver struct {
	t         *testing.T
	ctx       context.Context
	db        *homes.Homes
	config    *config.Authority
	store     *conversation.Store
	runtime   *providerruntime.Registry
	inventory *modeldiscovery.Authority
	models    []seam.ProviderModel
	parent    seam.Accepted
	origin    seam.AcceptedOrigin
	registry  *tools.Registry
	adapter   seam.ProviderAdapter
}

func newChildRouteObserver(t *testing.T) *childRouteObserver {
	t.Helper()
	f := &childRouteObserver{t: t, ctx: context.Background(), models: []seam.ProviderModel{{ID: "future-model"}}}
	root := t.TempDir()
	var err error
	f.db, err = homes.Open(filepath.Dir(filepath.Join(root, "child-observer.db")), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.db.Close() })
	if _, _, err = f.db.Migrate(f.ctx); err != nil {
		t.Fatal(err)
	}
	d, _ := providerconfig.DefaultRegistry().Lookup(providerconfig.RouteTypeAnthropicAPIMessages)
	modes := []seam.ExecutionMode{seam.ExecutionModeOrdinary}
	desired := providerconfig.Desired{SchemaVersion: 1,
		Vendors:      []providerconfig.Vendor{{ID: d.VendorID, Label: "Controlled provider", Enabled: true}},
		Accounts:     []providerconfig.Account{{ID: "observer-account", VendorID: d.VendorID, Label: "Observer", Enabled: true}},
		BillingLanes: []providerconfig.BillingLane{{ID: "observer-payer", IntendedClass: d.IntendedBillingClass}},
		Credentials: []providerconfig.CredentialReference{{ID: "observer-credential", AccountID: "observer-account", SourceID: "observer-source", Enabled: true,
			Uses: []providerconfig.CredentialUse{{RouteID: "observer-route", Modes: modes, ExpectedCredentialClass: d.CredentialClass}}}},
		Routes: []providerconfig.Route{{ID: "observer-route", AccountID: "observer-account", TypeID: d.ID, CredentialID: "observer-credential",
			BillingLaneID: "observer-payer", Modes: modes, Enabled: true, Settings: json.RawMessage(`{"schema_version":1,"base_url":"http://127.0.0.1:1"}`)}}}
	state, err := config.BuildProviderState(desired, map[string]int{"observer-route": 1}, providerconfig.DefaultRegistry())
	if err != nil {
		t.Fatal(err)
	}
	seed := config.Defaults().WithDataRoot(root)
	seed.Bindings, seed.Providers = nil, &state
	f.config, err = config.OpenAuthority(f.ctx, f.db, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.config.Close)
	f.runtime = providerruntime.New(providerruntime.Options{})
	t.Cleanup(f.runtime.Close)
	f.activate()
	f.inventory = modeldiscovery.New(f.db, f.runtime, nil)
	f.refresh()
	f.store = conversation.NewStore(f.db, nil)
	f.store.SetStandingAgentAuthority(f.config)
	f.store.SetConfigRevisionCheck(config.CheckRevisionTx)
	f.store.SetWorkRouteModelValidators(f.config.ValidateWorkRouteModel, f.config.ValidateWorkRouteModelDispatch)
	route, err := f.store.EnsureStandingRoute(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := f.store.OpenEndpoint(f.ctx, "child-observer-host")
	if err != nil {
		t.Fatal(err)
	}
	identity, err := hostprocess.Current(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.RegisterEndpointProcess(f.ctx, endpoint, identity); err != nil {
		t.Fatal(err)
	}
	opened, err := f.store.ResumeConversation(f.ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "observer-open", Endpoint: endpoint}, ConversationID: route.Target.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	f.origin = seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: opened.Attachment.AttachmentID,
		AttachmentRevision: opened.Attachment.Revision, ConversationID: route.Target.ConversationID}}
	choice, _, failure := routeModelChoiceReader(f.config, f.inventory)(f.ctx, seam.ConfigRevisionInt(1), f.selection())
	if failure != nil {
		t.Fatal(failure)
	}
	cmd := seam.SendCommand{CommandID: "observer-parent-command", ConversationID: route.Target.ConversationID, StandingAgentID: route.Target.StandingAgentID,
		ConversationHeadID: route.Target.HeadID, ExpectedConversationGeneration: route.Target.Generation, MessageID: "observer-parent-message",
		Input: seam.TextContent("Controlled local child admission observation"), RouteModel: &choice.RouteModelIntent, ExecutionMode: choice.ExecutionMode, Origin: &f.origin}
	f.parent = seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: "observer-parent-operation", TraceID: "observer-parent-trace",
		ConfigRevision: seam.ConfigRevisionInt(1), CreatedAt: time.Now().UTC()}, CommandID: cmd.CommandID, MessageID: cmd.MessageID,
		ConversationID: cmd.ConversationID, StandingAgentID: cmd.StandingAgentID, ConversationHeadID: cmd.ConversationHeadID,
		ExpectedConversationGeneration: cmd.ExpectedConversationGeneration, State: seam.AcceptanceAccepted, ReceiptID: "observer-parent-receipt",
		SelectedRouteModel: &choice, SelectedBinding: choice.BindingProjection()}
	if err = f.store.BeginDispatch(f.ctx, cmd, f.parent); err != nil {
		t.Fatal(err)
	}
	// The real journal admitted the controlled parent; no executor or provider
	// adapter is started, so no generation request can leave this observer.
	// The child tool registers turn ownership through a real (runtime-less)
	// message authority; a zero-value Authority has no logger and panics.
	messages := message.New(message.Config{Store: f.store, Journal: f.store, LiveControls: f.store})
	t.Cleanup(messages.Close)
	f.registry = tools.NewRegistry()
	f.registry.RegisterRich(toolschild.Definition(), toolschild.Handler(toolschild.Config{Lifetime: f.ctx, Store: f.store, Messages: messages,
		ReadConfig: f.config.Read, QualifyRouteModel: routeModelChoiceReader(f.config, f.inventory)}))
	return f
}

func (f *childRouteObserver) selection() seam.RouteModelIntent {
	return seam.RouteModelIntent{AccountID: "observer-account", RouteInstanceID: "observer-route", RouteTypeID: providerconfig.RouteTypeAnthropicAPIMessages,
		BillingLaneID: "observer-payer", VendorModelID: "future-model", ExecutionMode: seam.ExecutionModeOrdinary}
}

func (f *childRouteObserver) activate() {
	f.t.Helper()
	snapshot, err := f.config.Read(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	key := providerruntime.ResourceKey{RouteInstanceID: "observer-route", Generation: snapshot.Config.Providers.RouteGenerations["observer-route"]}
	var owners []providerruntime.ResourceOwner
	if f.runtime.Diagnostics().ActiveRevision == 0 {
		owners = []providerruntime.ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}}
	}
	candidate, err := f.runtime.PrepareRoutes(snapshot.Revision, nil, []providerruntime.RouteResource{{Key: key, AccountID: "observer-account", RouteType: providerconfig.RouteTypeAnthropicAPIMessages,
		CredentialReference: "observer-credential", CredentialGeneration: 5, Credential: childObserverCredential{},
		DiscoverModels: func(context.Context, seam.CredentialHandle) (seam.ProviderModelList, error) {
			return seam.ProviderModelList{Models: f.models}, nil
		}, AdapterForModel: func(seam.BindingCoordinate) (seam.ProviderAdapter, error) { return f.adapter, nil }}},
		owners)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err = f.runtime.Activate(f.ctx, f.runtime.Diagnostics().ActiveRevision, candidate,
		func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
			return providerruntime.Committed, nil
		}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *childRouteObserver) refresh() seam.OpaqueID {
	f.t.Helper()
	snapshot, err := f.config.Read(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	observed, err := f.inventory.RefreshRoute(f.ctx, snapshot.Revision, modeldiscovery.RouteCoordinate{AccountID: "observer-account", RouteInstanceID: "observer-route",
		RouteTypeID: providerconfig.RouteTypeAnthropicAPIMessages, RouteGeneration: snapshot.Config.Providers.RouteGenerations["observer-route"], CredentialReference: "observer-credential"})
	if err != nil {
		f.t.Fatal(err)
	}
	return observed.ID
}

func (f *childRouteObserver) spawn(id string, selected *seam.RouteModelIntent, input string) (seam.ChildAdmission, error) {
	f.t.Helper()
	args, _ := json.Marshal(map[string]any{"action": "spawn", "standing_agent_id": f.parent.StandingAgentID, "input": input, "route_model": selected})
	ctx := tools.WithExecutionContext(f.ctx, tools.ExecutionContext{OperationID: f.parent.OperationID, ConfigRevision: f.parent.ConfigRevision,
		ToolCallID: id, StandingAgentID: f.parent.StandingAgentID, AcceptedOrigin: &f.origin})
	result, err := f.registry.Run(ctx, tools.ToolCall{ID: id, Name: "child", Arguments: args})
	if err != nil {
		return seam.ChildAdmission{}, err
	}
	if result.IsError {
		return seam.ChildAdmission{}, &childObserverError{result.Content}
	}
	// The tool intentionally returns a compact lifecycle projection, not the
	// immutable admission receipt. Read the receipt through the same child
	// producer authority used by status/cancel instead of unmarshalling that
	// projection into the larger seam type (which silently zeroes omitted data).
	var reply struct {
		WorkOriginID seam.OpaqueID `json:"work_origin_id"`
	}
	if err = json.Unmarshal([]byte(result.Content), &reply); err != nil {
		return seam.ChildAdmission{}, err
	}
	producer, _, err := f.store.OpenChildMessageProducer(f.ctx, f.ctx, f.parent.OperationID, reply.WorkOriginID)
	if err != nil {
		return seam.ChildAdmission{}, err
	}
	return f.store.ReadChildAdmission(f.ctx, producer, reply.WorkOriginID)
}

type childObserverError struct{ message string }

func (e *childObserverError) Error() string { return e.message }
