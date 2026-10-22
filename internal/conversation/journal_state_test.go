package conversation

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// SQLite support for the hydration wire: persisted admission is visible even
// without a provider attempt, and endpoint comparison is not a liveness claim.
func TestHydrationRetainsUnresolvedDispatchState(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "state.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := NewStore(l, nil)
	route, err := s.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	open := func(host, command seam.OpaqueID) seam.AttachmentCoordinate {
		e, err := s.OpenEndpoint(ctx, host)
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{
			CatalogActionOwner: seam.CatalogActionOwner{CommandID: command, Endpoint: e}, ConversationID: route.Target.ConversationID})
		if err != nil {
			t.Fatal(err)
		}
		return seam.AttachmentCoordinate{Endpoint: e, AttachmentID: r.Attachment.AttachmentID,
			AttachmentRevision: r.Attachment.Revision, ConversationID: route.Target.ConversationID}
	}
	owner, observer := open("owner", "open-owner"), open("observer", "open-observer")
	empty, err := s.HydrateConversation(ctx, observer)
	if err != nil || empty.Dispatches == nil || len(empty.Dispatches) != 0 {
		t.Fatalf("empty dispatch list must be nonnil: %v", err)
	}
	stamp := time.Now().UTC()
	cmd := seam.SendCommand{CommandID: "send-command", ConversationID: route.Target.ConversationID, StandingAgentID: route.Target.StandingAgentID,
		ConversationHeadID: route.Target.HeadID, ExpectedConversationGeneration: route.Target.Generation,
		Input: seam.TextContent("Synthetic retained input"), Origin: &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: owner}}
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: "retained-op", CreatedAt: stamp},
		CommandID: cmd.CommandID, ConversationID: cmd.ConversationID, State: seam.AcceptanceAccepted,
		SelectedBinding: seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
			RouteTypeID: "route-type", RouteGeneration: 1, VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}}
	if err = s.BeginDispatch(ctx, cmd, accepted); err != nil {
		t.Fatal(err)
	}
	view, err := s.HydrateConversation(ctx, observer)
	if err != nil || len(view.Dispatches) != 1 {
		t.Fatalf("missing unresolved dispatch: %v", err)
	}
	if view.ModelChoice == nil || view.ModelChoice.Source != "none" || view.ModelChoice.RouteModel != nil {
		t.Fatal("a binding-only accepted frame became a route model choice")
	}
	d := view.Dispatches[0]
	if d.OperationID != accepted.OperationID || d.CommandID != cmd.CommandID || d.State != "accepted" || !d.Active ||
		d.EffectStartedAt != nil || d.SameEndpoint || d.OwningEndpointID != owner.Endpoint.EndpointID ||
		d.OwningEndpointGeneration != owner.Endpoint.Generation || !d.AcceptedAt.Equal(stamp) ||
		d.ExpectedHeadID != cmd.ConversationHeadID || d.ExpectedGeneration != cmd.ExpectedConversationGeneration {
		t.Fatal("saved dispatch facts changed during hydration")
	}
	if len(view.PendingFrames) != 1 || len(view.Transcript.Entries) != 0 {
		t.Fatal("accepted input did not remain outside completed history")
	}
	if view.Transcript.Entries == nil {
		t.Fatal("empty transcript must encode as an array for new-conversation hydration")
	}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err = json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if string(wire["effect_started_at"]) != "null" {
		t.Fatal("absent effect marker must be explicit null")
	}
	local, err := s.HydrateConversation(ctx, owner)
	if err != nil || !local.Dispatches[0].SameEndpoint {
		t.Fatalf("same endpoint comparison failed: %v", err)
	}
	if err = s.MarkDispatchStarted(ctx, accepted.OperationID); err != nil {
		t.Fatal(err)
	}
	started, err := s.HydrateConversation(ctx, observer)
	if err != nil || len(started.Dispatches) != 1 || started.Dispatches[0].EffectStartedAt == nil || started.Dispatches[0].State != "started" {
		t.Fatalf("effect marker missing from unresolved state: %v", err)
	}
	// Closing the owner's endpoint does not reinterpret or retire its request.
	if err = s.CloseEndpoint(ctx, owner.Endpoint); err != nil {
		t.Fatal(err)
	}
	retained, err := s.HydrateConversation(ctx, observer)
	if err != nil || len(retained.Dispatches) != 1 || !retained.Dispatches[0].Active {
		t.Fatalf("endpoint close reinterpreted the dispatch: %v", err)
	}
}
