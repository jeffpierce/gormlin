package conversation

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type inboxHoldLostAckJournal struct {
	seam.DispatchJournal
	calls atomic.Int32
}

func (j *inboxHoldLostAckJournal) BeginDispatch(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted) error {
	j.calls.Add(1)
	if err := j.DispatchJournal.BeginDispatch(ctx, cmd, accepted); err != nil {
		return err
	}
	return &seam.InboxStartAdmissionUnsettledError{OperationID: accepted.OperationID, Cause: errors.New("synthetic lost admission acknowledgment")}
}

type inboxHoldResolver struct{}

func (inboxHoldResolver) Reference() seam.CredentialReferenceID { return "credential" }
func (inboxHoldResolver) Resolve(context.Context) (seam.CredentialHandle, error) {
	return stopWitnessCredential{}, nil
}

func TestRealInboxPumpRetainsLostAdmissionAck(t *testing.T) {
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
	endpoint := seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: "principal"}
	live.mu.Lock()
	live.endpoints[endpoint.EndpointID] = &liveEndpoint{endpoint: endpoint}
	live.mu.Unlock()
	t.Cleanup(func() { live.mu.Lock(); delete(live.endpoints, endpoint.EndpointID); live.mu.Unlock() })
	attachment, err := openAttachment(ctx, endpoint, target.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	coord := seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: attachment.AttachmentID, AttachmentRevision: attachment.Revision, ConversationID: target.ConversationID}
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-ANTHROPIC-API-MESSAGES", RouteGeneration: 1, VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}
	id := seam.NewOpaqueID()
	_, err = s.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: coord, ItemID: id, Content: seam.TextContent("held input"), Mode: "accumulate", FallbackBinding: &binding})
	if err != nil {
		t.Fatal(err)
	}
	journal := &inboxHoldLostAckJournal{DispatchJournal: s}
	adapter := &stopWitnessAdapter{}
	a := message.New(message.Config{Store: s, Journal: journal, Adapters: map[seam.OpaqueID]seam.ProviderAdapter{"binding": adapter},
		Resolvers: map[seam.OpaqueID]seam.CredentialResolver{"binding": inboxHoldResolver{}}, Catalog: message.Catalog{"binding": binding}, Classifier: stopWitnessClassifier{}, ConfigRevision: seam.ConfigRevisionInt(1)})
	t.Cleanup(a.Close)
	a.ResumeInbox(coord)
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		item, ok := s.ReadInboxItem(id)
		if ok && item.Cause == "inbox_start_unknown" {
			break
		}
		select {
		case <-deadline.C:
			t.Fatalf("pending hold not observed: %+v", item)
		case <-time.After(5 * time.Millisecond):
		}
	}
	f := s.flight()
	f.mu.Lock()
	hold := f.inboxStartHolds[target.ConversationID]
	if hold == nil || hold.operation == "" || hold.command == "" {
		f.mu.Unlock()
		t.Fatal("missing exact hold identity")
	}
	operation, command := hold.operation, hold.command
	f.mu.Unlock()
	if _, err = s.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: coord, ItemID: id, ExpectedRevision: 1, Content: seam.TextContent("changed")}, false); err == nil {
		t.Fatal("held message was edited")
	}
	a.ResumeInbox(coord)
	for adapter.calls.Load() == 0 {
		select {
		case <-deadline.C:
			item, _ := s.ReadInboxItem(id)
			t.Fatalf("original operation was not dispatched after reconciliation: %+v", item)
		case <-time.After(5 * time.Millisecond):
		}
	}
	item, _ := s.ReadInboxItem(id)
	if item.OperationID != operation || hold.command != command || journal.calls.Load() != 1 || adapter.calls.Load() != 1 {
		t.Fatalf("retry changed original identity or duplicated dispatch: operation=%s command=%s journal=%d adapter=%d", item.OperationID, hold.command, journal.calls.Load(), adapter.calls.Load())
	}
}
