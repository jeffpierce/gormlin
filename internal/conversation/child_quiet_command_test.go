package conversation

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPendingQuietCommandKeepsOriginalOwnerAndEndpoint(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	parent := seam.ConversationCoordinate{ConversationID: "quiet-parent", StandingAgentID: "quiet-agent", HeadID: "quiet-head"}
	child := seam.ConversationCoordinate{ConversationID: "quiet-child", StandingAgentID: "child-agent", HeadID: "child-head"}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource", PrincipalID: "principal", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: "result", ReceiptID: "receipt", ResultSequence: 1, ChildWorkOriginID: "origin", Producer: identity, Child: child, Parent: parent, Outcome: seam.OutcomeCompleted, Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: "operation", ReceiptID: "source"}, CreatedAt: time.Now().UTC()}
	rec := childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: obs.ChildWorkOriginID, Producer: identity, Child: child, Destination: parent}, Results: []seam.ChildResultObservation{obs}}
	body, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: string(obs.ChildWorkOriginID), Kind: childJobKind, State: jobfiles.StateDone, Body: body}); err != nil {
		t.Fatal(err)
	}
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	cmd := seam.ChildResultPublishCommand{CommandID: "command", ProducerRevision: 1, ResultID: obs.ResultID, Parent: parent, ExpectedConfigRevision: 7,
		OriginalAttachment: &seam.AttachmentCoordinate{AttachmentID: "attachment", AttachmentRevision: 2, ConversationID: parent.ConversationID, Endpoint: seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal", HostID: "host"}}}
	quiet := childQuietResult{ChildWorkOriginID: obs.ChildWorkOriginID, ResultID: obs.ResultID, ReceiptID: "quiet-receipt"}
	if err = holdQuietPublication(st, h.Jobs, identity, cmd, obs, quiet); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { releaseQuietPublication(st, obs.ResultID) })
	cmd.OriginalAttachment.Endpoint.PrincipalID = "mutated"
	got, found, err := s.PendingQuietPublicationCommand(ctx, producer, obs)
	if err != nil || !found || got.ExpectedConfigRevision != 7 || got.OriginalAttachment == nil || got.OriginalAttachment.Endpoint.PrincipalID != "principal" || got.OriginalAttachment.Endpoint.HostID != "host" {
		t.Fatalf("original quiet command was not retained: %+v found=%v err=%v", got, found, err)
	}
	foreign := identity
	foreign.PrincipalID = "other-principal"
	other, err := s.NewWorkProducer(ctx, foreign, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.PendingQuietPublicationCommand(ctx, other, obs); err == nil {
		t.Fatal("another producer read the pending command")
	}
	changed := obs
	changed.Source.ReceiptID = "other-source"
	if _, _, err = s.PendingQuietPublicationCommand(ctx, producer, changed); err == nil {
		t.Fatal("a changed child result read the pending command")
	}
}
