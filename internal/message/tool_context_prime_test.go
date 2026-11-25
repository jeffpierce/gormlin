package message

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type primeProvenanceStore struct {
	seam.MessageStore
	checked seam.OpaqueID
}

func (s *primeProvenanceStore) IsDelegatedConversation(_ context.Context, id seam.OpaqueID) (bool, error) {
	s.checked = id
	return id == "child", nil
}

func TestPrimeMutationInboxProvenanceFromDispatch(t *testing.T) {
	store := &primeProvenanceStore{}
	authority := &Authority{store: store, log: slog.New(slog.DiscardHandler)}
	operator := false
	for _, tc := range []struct {
		conversation, provenance, refusal string
	}{
		{"prime", "prime_wake", ""},
		{"child", "child_conversation", "delegated_work"},
	} {
		id := seam.OpaqueID(tc.conversation)
		store.checked = ""
		origin := &seam.AcceptedOrigin{Kind: "local-gui", InboxOperator: &operator,
			AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: id, AttachmentID: "attachment"}}
		job := &dispatchJob{cmd: seam.SendCommand{StandingAgentID: seam.StandingAgentID, ConversationID: id, Origin: origin},
			op: &opState{operationID: "op"}}
		ctx, cancel := dispatchToolContext(authority, job)
		if store.checked != "" {
			t.Fatal("dispatch looked up provenance before a protected call")
		}
		provenance, refusal := tools.PrimeMutationAuthority(ctx)
		cancel(nil)
		if provenance != tc.provenance || refusal != tc.refusal || store.checked != id {
			t.Fatalf("%s: provenance = %q, refusal = %q, looked up %q", id, provenance, refusal, store.checked)
		}
	}
}

// The Palace save path stamps the host's verdict on the dispatch stamp: a DAG
// task running as Prime carries a refusal, Prime's own turn does not.
func TestPalaceWriterStampCarriesPrimeVerdict(t *testing.T) {
	authority := &Authority{store: &primeProvenanceStore{}, log: slog.New(slog.DiscardHandler)}
	for _, tc := range []struct {
		name, provenance, refusal string
		origin                    *seam.AcceptedOrigin
	}{
		{"primary turn", "primary_prime_turn", "", &seam.AcceptedOrigin{Kind: "local-gui",
			AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "prime", AttachmentID: "attachment"}}},
		{"dag task as prime", "dag_worker", "delegated_work", &seam.AcceptedOrigin{Kind: "work",
			AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "dag"},
			Work:                 &seam.AcceptedWorkOrigin{OriginKind: "child", Producer: seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind}}}},
	} {
		job := &dispatchJob{cmd: seam.SendCommand{StandingAgentID: seam.StandingAgentID, ConversationID: tc.origin.ConversationID, Origin: tc.origin},
			op: &opState{operationID: "op"}}
		ctx, cancel := dispatchToolContext(authority, job)
		ctx = tools.WithPrimeProvenance(ctx)
		cancel(nil)
		stamp, ok := seam.WriterFrom(ctx)
		if !ok || stamp.Principal != string(seam.StandingAgentID) || stamp.Provenance != tc.provenance || stamp.Refusal != tc.refusal {
			t.Fatalf("%s: stamp = %+v ok=%v, want provenance %q refusal %q", tc.name, stamp, ok, tc.provenance, tc.refusal)
		}
	}
}
