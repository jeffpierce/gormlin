package dag

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCreateDAGDetachesAcceptedInput(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	log := slog.New(slog.DiscardHandler)
	h, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	descriptor, ok := providerconfig.DefaultRegistry().Lookup(providerconfig.RouteTypeAnthropicAPIMessages)
	if !ok {
		t.Fatal("route descriptor unavailable")
	}
	seed := config.Defaults().WithDataRoot(root)
	seed.Providers = &config.ProviderState{RouteGenerations: map[string]int{"route": 4}, Desired: providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion,
		Vendors:      []providerconfig.Vendor{{ID: descriptor.VendorID, Label: "Anthropic", Enabled: true}},
		Accounts:     []providerconfig.Account{{ID: "account", VendorID: descriptor.VendorID, Label: "Personal", Enabled: true}},
		BillingLanes: []providerconfig.BillingLane{{ID: "payer", IntendedClass: descriptor.IntendedBillingClass}},
		Credentials:  []providerconfig.CredentialReference{{ID: "credential", AccountID: "account", SourceID: "source", Enabled: true, Uses: []providerconfig.CredentialUse{{RouteID: "route", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, ExpectedCredentialClass: descriptor.CredentialClass}}}},
		Routes:       []providerconfig.Route{{ID: "route", AccountID: "account", TypeID: descriptor.ID, CredentialID: "credential", BillingLaneID: "payer", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, Enabled: true}}}}
	authority, err := config.OpenAuthorityWithOptions(ctx, h, seed, config.InitialSeedOptions{}, log)
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close()
	conversations := conversation.NewStore(h, log)
	endpoint, err := conversations.OpenEndpoint(ctx, seam.NewOpaqueID())
	if err != nil {
		t.Fatal(err)
	}
	defer conversations.CloseEndpoint(ctx, endpoint)
	if err = conversations.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	conversations.SetCurrentEndpoint(endpoint)
	created, err := conversations.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}})
	if err != nil {
		t.Fatal(err)
	}
	if created.Attachment == nil {
		t.Fatal("conversation attachment missing")
	}
	s, err := NewStore(StoreConfig{Homes: h, Conversations: conversations, Configuration: authority, Logger: log, Pools: onePool{pool: routing.Pool{ID: "pool"}}})
	if err != nil {
		t.Fatal(err)
	}
	supported := true
	capabilities := &seam.ModelCapabilities{ToolCalling: &supported}
	parentRoute := &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: seam.OpaqueID(descriptor.ID), RouteGeneration: 4, CredentialReference: "credential", CredentialGeneration: 7, ConfigurationRevision: authority.Current().Revision, BillingLaneID: "payer", VendorModelID: "claude-opus-5-5", ExecutionMode: seam.ExecutionModeOrdinary}, ObservationAt: time.Now().UTC(), Capabilities: capabilities}
	pool := &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{PoolID: "pool"}, ObservationProvenance: seam.RouteModelObservationUnavailable, Capabilities: capabilities}
	deps := []string{"first"}
	cmd := seam.DAGCreateCommand{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: created.Attachment.AttachmentID, AttachmentRevision: created.Attachment.Revision, ConversationID: created.Conversation.ConversationID}, CommandID: seam.NewOpaqueID(), ExpectedHeadID: created.Conversation.HeadID, ExpectedGeneration: created.Conversation.Generation, ExpectedConfigRevision: authority.Current().Revision, ParentRouteModel: parentRoute,
		Definition: seam.DAGDefinition{Title: "test", Tasks: []seam.DAGTaskSpec{{Key: "first", Title: "First", StandingAgentID: seam.StandingAgentID, Instructions: "first", RouteModel: pool}, {Key: "second", Title: "Second", StandingAgentID: seam.StandingAgentID, Instructions: "second", RouteModel: pool, DependsOn: deps}}}}
	out, err := s.CreateDAG(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	// An exact replay returns the original receipt before current route or
	// target checks; changing the original request cannot create another run.
	replay, err := s.CreateDAG(ctx, cmd)
	if err != nil || replay != out {
		t.Fatalf("create replay differs: got %+v, want %+v: %v", replay, out, err)
	}
	forged := cmd
	forged.Endpoint.HostID = seam.NewOpaqueID()
	if disclosed, err := s.CreateDAG(ctx, forged); err == nil || disclosed.ReceiptID != "" {
		t.Fatalf("unregistered endpoint obtained a replay: %+v %v", disclosed, err)
	}
	changed := cmd
	changed.Definition.Title = "changed request"
	if _, err = s.CreateDAG(ctx, changed); err == nil {
		t.Fatal("changed request reused an original command identity")
	}
	// Simulate interruption after the run was written and before the separate
	// command result was saved. A peer Store must recover the exact receipt
	// from the original target marker, without a second run creation.
	interrupted := cmd
	interrupted.CommandID = seam.NewOpaqueID()
	request, err := canonicalDAGCreateRequest(interrupted)
	if err != nil {
		t.Fatal(err)
	}
	var pending jobfiles.DAGReplayBegin
	runID := seam.NewOpaqueID()
	err = h.Jobs.BeginDAGReplay(ctx, jobfiles.DAGReplayRequest{PrincipalID: string(endpoint.PrincipalID), CommandID: string(interrupted.CommandID), Operation: "create", RunID: string(runID), CanonicalRequest: request}, jobfiles.DefaultDAGReplayLimits(), &pending)
	if err != nil || !pending.Created {
		t.Fatalf("reserve original create: %+v %v", pending, err)
	}
	marker := &runCreateReplayMarker{IntentJobID: pending.Job.ID, PrincipalID: endpoint.PrincipalID, CommandID: interrupted.CommandID, Request: request,
		Result: seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: interrupted.CommandID, ReceiptID: seam.NewOpaqueID(), RunID: runID, Disposition: "created"}}
	original, err := s.createDAGCurrent(ctx, interrupted, marker)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := NewStore(StoreConfig{Homes: h, Conversations: conversations, Configuration: authority, Logger: log, Pools: onePool{pool: routing.Pool{ID: "pool"}}})
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := peer.CreateDAG(ctx, interrupted)
	if err != nil || recovered != original {
		t.Fatalf("recovered create differs: got %+v, want %+v: %v", recovered, original, err)
	}
	stop := seam.DAGTaskCommand{Endpoint: endpoint, CommandID: seam.NewOpaqueID(), Action: seam.DAGActionStopRun, RunID: out.RunID, ExpectedRunRevision: 1}
	stopped, err := s.ControlDAG(ctx, stop)
	if err != nil {
		t.Fatal(err)
	}
	stoppedAgain, err := s.ControlDAG(ctx, stop)
	if err != nil || stoppedAgain != stopped {
		t.Fatalf("stop replay differs: got %+v, want %+v: %v", stoppedAgain, stopped, err)
	}
	stop.ExpectedRunRevision++
	if _, err := s.ControlDAG(ctx, stop); err == nil {
		t.Fatal("changed stop reused an original command identity")
	}
	// A Stop whose run write completed but whose replay result did not is
	// recovered from the same atomic target marker by a peer Store.
	pendingStop := seam.DAGTaskCommand{Endpoint: endpoint, CommandID: seam.NewOpaqueID(), Action: seam.DAGActionStopRun, RunID: original.RunID, ExpectedRunRevision: 1}
	stopRequest, err := canonicalDAGControlRequest(pendingStop)
	if err != nil {
		t.Fatal(err)
	}
	var stopIntent jobfiles.DAGReplayBegin
	err = h.Jobs.BeginDAGReplay(ctx, jobfiles.DAGReplayRequest{PrincipalID: string(endpoint.PrincipalID), CommandID: string(pendingStop.CommandID), Operation: string(pendingStop.Action), RunID: string(pendingStop.RunID), CanonicalRequest: stopRequest}, jobfiles.DefaultDAGReplayLimits(), &stopIntent)
	if err != nil || !stopIntent.Created {
		t.Fatalf("reserve original stop: %v", err)
	}
	stopMarker := &runControlReplayMarker{IntentJobID: stopIntent.Job.ID, PrincipalID: endpoint.PrincipalID, CommandID: pendingStop.CommandID, Request: stopRequest}
	originalStop, err := peer.controlDAGCurrent(context.WithValue(ctx, controlReplayKey{}, stopMarker), pendingStop)
	if err != nil {
		t.Fatal(err)
	}
	recoveredStop, err := s.ControlDAG(ctx, pendingStop)
	if err != nil || recoveredStop != originalStop {
		t.Fatalf("recovered stop differs: got %+v, want %+v: %v", recoveredStop, originalStop, err)
	}
	parentRoute.VendorModelID = "changed"
	pool.PoolID = "changed"
	*capabilities.ToolCalling = false
	deps[0] = "changed"
	if err = s.read(out.RunID, func(r *runDoc) error {
		if r.ParentBinding.RouteModel.VendorModelID != "claude-opus-5-5" || r.Tasks[0].Spec.RouteModel.PoolID != "pool" || r.Tasks[1].Spec.DependsOn[0] != "first" || !*r.ParentBinding.RouteModel.Capabilities.ToolCalling || !*r.Tasks[0].Binding.RouteModel.Capabilities.ToolCalling {
			t.Fatal("caller-owned create input changed the live run")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
