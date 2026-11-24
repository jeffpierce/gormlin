package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestOperatorOrphanResolvesSavedDispatchAndRechecksOwner(t *testing.T) {
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
	_, desktop, process := viewerStartupDesktop(t, s)
	saveViewerStartupTab(t, s, desktop, target.ConversationID)
	viewer, opened, err := s.OpenViewerStartup(ctx, desktop)
	if err != nil {
		t.Fatal(err)
	}
	defer s.CloseEndpoint(ctx, viewer)
	if opened.Attachment == nil {
		t.Fatal("viewer attachment missing")
	}

	operation := seam.NewOpaqueID()
	origin, err := json.Marshal(struct {
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}{desktop})
	if err != nil {
		t.Fatal(err)
	}
	intent := dispatchIntent{OperationID: string(operation), ConversationID: string(target.ConversationID),
		ExpectedHeadID: "earlier-head", ExpectedGeneration: 14, Active: true, OriginJSON: string(origin),
		AcceptedJSON: `{"selected_binding":{"execution_mode":"ordinary","model_binding_id":"binding"}}`,
		CommandJSON:  `{"execution_mode":"ordinary","model_binding_id":"binding"}`}
	if err := admitDispatchIntent(intent); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		journal.mu.Lock()
		delete(journal.intents, string(operation))
		journal.mu.Unlock()
	})

	state := "dead"
	s.SetHostProcessObserver(func(_ context.Context, got seam.HostProcessIdentity) seam.HostProcessObservation {
		if got != process {
			t.Fatalf("observed the wrong process: %+v", got)
		}
		return seam.HostProcessObservation{State: state, ObservedAt: time.Now()}
	})
	req := seam.OrphanInspectRequest{OperationID: operation, AttachmentCoordinate: seam.AttachmentCoordinate{
		Endpoint: viewer, ConversationID: target.ConversationID, AttachmentID: opened.Attachment.AttachmentID}}
	inspection, err := s.InspectOrphan(ctx, req)
	if err != nil || !inspection.ReleaseAllowed || inspection.HeadID != "earlier-head" || inspection.Generation != 14 {
		t.Fatalf("inspection did not resolve the saved operation: %+v, %v", inspection, err)
	}
	for _, state = range []string{"alive", "unavailable"} {
		_, err = s.ReleaseOrphan(ctx, seam.OrphanReleaseCommand{OrphanInspectRequest: req, CommandID: seam.NewOpaqueID()})
		var typed seam.TypedError
		if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "fresh_owner_not_dead" {
			t.Fatalf("release while owner is %s: %v", state, err)
		}
		saved, found := dispatchIntentFor(string(operation))
		if !found || !saved.Active {
			t.Fatalf("release changed the dispatch while owner is %s", state)
		}
	}
}
