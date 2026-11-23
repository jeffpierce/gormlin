package message

import (
	"context"
	"io"
	"log/slog"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type localSuccessorInboxStore struct {
	seam.MessageStore
	seam.InboxStore
	seam.ContextRolloverStore
	seam.ConversationCatalogStore
	committed bool
	calls     []seam.InboxSubmit
}

func (s *localSuccessorInboxStore) ReadContextSuccessor(_ context.Context, id seam.OpaqueID) (seam.ContextRollover, error) {
	if id == "old" && s.committed {
		next := seam.ConversationCoordinate{ConversationID: "new"}
		return seam.ContextRollover{CommandID: "rollover", Phase: "committed", Predecessor: seam.ConversationCoordinate{ConversationID: "old"}, Successor: &next}, nil
	}
	return seam.ContextRollover{}, nil
}
func (s *localSuccessorInboxStore) ResumeConversation(_ context.Context, cmd seam.ResumeConversationCommand) (seam.ConversationMutation, error) {
	return seam.ConversationMutation{Attachment: &seam.ConversationAttachment{AttachmentID: "new-attachment", Revision: 2, ConversationID: cmd.ConversationID}}, nil
}
func (s *localSuccessorInboxStore) SubmitInbox(_ context.Context, cmd seam.InboxSubmit) (seam.InboxItem, error) {
	s.calls = append(s.calls, cmd)
	if len(s.calls) == 1 {
		s.committed = true
		return seam.InboxItem{}, seam.ErrInboxSuccessorChanged
	}
	return seam.InboxItem{ItemID: cmd.ItemID, ConversationID: cmd.ConversationID}, nil
}
func TestLocalInboxSuccessorRetryKeepsIntent(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		store := &localSuccessorInboxStore{}
		op := &opState{conversationID: "old", operationID: "original-operation", binding: seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", VendorModelID: "model"}}
		a := &Authority{store: store, log: slog.New(slog.NewTextHandler(io.Discard, nil)), closing: true, inFlight: map[seam.OpaqueID]*opState{op.operationID: op}, finishContextRollover: func(context.Context, seam.OpaqueID) ([]seam.ContextRollover, error) { return nil, nil }}
		cmd := seam.InboxSubmit{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}, AttachmentID: "old-attachment", AttachmentRevision: 1, ConversationID: "old"}, ItemID: "same-item", Content: seam.TextContent("same input"), Mode: "interrupt"}
		if explicit {
			cmd.RouteModel = &seam.RouteModelIntent{AccountID: "selected-account", BillingLaneID: "payer", VendorModelID: "chosen"}
		}
		item, err := a.SubmitInbox(context.Background(), cmd)
		if err != nil || item.ConversationID != "new" {
			t.Fatalf("explicit=%t item=%+v err=%v", explicit, item, err)
		}
		if len(store.calls) != 2 {
			t.Fatalf("calls=%d", len(store.calls))
		}
		first, second := store.calls[0], store.calls[1]
		if first.ItemID != second.ItemID || first.Mode != second.Mode || first.InterruptOperationID != "original-operation" || second.InterruptOperationID != first.InterruptOperationID || !reflect.DeepEqual(first.Content, second.Content) || !reflect.DeepEqual(first.RouteModel, second.RouteModel) || !reflect.DeepEqual(first.FallbackBinding, second.FallbackBinding) || first.ConversationID != "old" || second.ConversationID != "new" {
			t.Fatalf("changed request first=%+v second=%+v", first, second)
		}
	}
}
