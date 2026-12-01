package dag

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCreateDAGDetachesAcceptedInput(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	log := slog.New(slog.DiscardHandler)
	h, err := openDAGTestHomesAtRoot(t, root, log)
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
	longTitle := cmd
	longTitle.CommandID = seam.NewOpaqueID()
	longTitle.Definition.Title = strings.Repeat("界", 201)
	titleLogs := &lockedBuffer{}
	priorLogger := s.log
	s.log = slog.New(slog.NewTextHandler(titleLogs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	titleRun, err := s.CreateDAG(ctx, longTitle)
	s.log = priorLogger
	if err != nil {
		t.Fatalf("long title refused the whole DAG submission: %v", err)
	}
	if !strings.Contains(titleLogs.String(), "DAG run title truncated") || !strings.Contains(titleLogs.String(), "original_runes=201") || !strings.Contains(titleLogs.String(), "kept_runes=200") {
		t.Fatalf("title truncation receipt missing exact sizes: %s", titleLogs.String())
	}
	if err = s.read(titleRun.RunID, func(r *runDoc) error {
		want := strings.Repeat("界", 199) + "…"
		var definition seam.DAGDefinition
		if decodeErr := json.Unmarshal(r.Definition, &definition); decodeErr != nil {
			return decodeErr
		}
		if r.Title != want || definition.Title != want {
			t.Fatalf("saved title=%q definition title=%q, want 199 original runes followed by ellipsis", r.Title, definition.Title)
		}
		return nil
	}); err != nil {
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
	err = h.Jobs.BeginDAGReplay(ctx, jobfiles.DAGReplayRequest{PrincipalID: string(endpoint.PrincipalID), CommandID: string(interrupted.CommandID), Operation: "create", RunID: string(runID), CanonicalRequest: request}, &pending)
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
	// stop_run has no command ledger: a repeat is a success with a disposition, whatever its command id.
	stop := seam.DAGTaskCommand{Endpoint: endpoint, CommandID: seam.NewOpaqueID(), Action: seam.DAGActionStopRun, RunID: out.RunID}
	stopped, err := s.ControlDAG(ctx, stop)
	if err != nil || stopped.Disposition != "stop_requested" {
		t.Fatalf("stop: %+v %v", stopped, err)
	}
	stop.CommandID = seam.NewOpaqueID()
	if again, err := s.ControlDAG(ctx, stop); err != nil || again.Disposition != "already_stopping" && again.Disposition != "already_terminal" {
		t.Fatalf("repeat stop must succeed with a disposition: %+v %v", again, err)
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
