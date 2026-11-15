package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestLegacyChildPublicationRequiresCommittedExactParentItem(t *testing.T) {
	ctx := context.Background()
	s, h := rosterPrincipalFixture(t, []seam.WorkProducerIdentity{rosterOwner("p", "parent-op", "placeholder")})
	parent, err := createRootWithTitleSource(ctx, "parent-agent", "Parent", "manual")
	if err != nil {
		t.Fatal(err)
	}
	origin := rosterFixtureID(t, 0)
	job, err := h.Jobs.Read(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	var rec childOriginRecord
	if err = json.Unmarshal(job.Body, &rec); err != nil {
		t.Fatal(err)
	}
	rec.Admission.Producer.ConversationID = parent.ConversationID
	rec.Admission.Source = parent
	rec.Admission.Destination = parent
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: "legacy-result", ReceiptID: "result-receipt", ResultSequence: 1, ChildWorkOriginID: origin,
		Producer: rec.Admission.Producer, Parent: parent, Child: rec.Admission.Child, Outcome: seam.OutcomeCompleted, Response: &seam.Content{Blocks: seam.TextContent("done").Blocks},
		Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: "legacy-source-operation", ReceiptID: "legacy-source-receipt"}}
	pub := seam.ChildResultPublication{ResultID: obs.ResultID, ResultReceiptID: obs.ReceiptID, Wake: seam.WakeAdmission{WorkOriginID: "legacy-wake", Producer: obs.Producer, Source: parent, Destination: parent, ParentWorkOriginID: &origin}}
	rec.Results, rec.Publications = []seam.ChildResultObservation{obs}, []seam.ChildResultPublication{pub}
	job.Body, _ = json.Marshal(rec)
	job.State = jobfiles.StateDone
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	candidate := ChildRestartCandidate{Origin: origin, ResultID: obs.ResultID}
	got, err := s.ClassifyRestartCandidate(ctx, candidate)
	if err != nil || got.Case != RestartReview || s.ChildResultSettled(obs.ResultID) || s.ChildOriginWaiting(origin) == 0 {
		t.Fatalf("legacy receipt silently settled: %+v %v", got, err)
	}
	row := seam.WorkerRosterRow{WorkOriginID: origin}
	s.annotateLegacyChildDelivery(ctx, &row)
	if row.Error == nil || !strings.Contains(row.Error.Message, "unconfirmed") {
		t.Fatalf("review not visible: %+v", row)
	}
	producer, err := s.NewWorkProducer(ctx, obs.Producer, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	pending, err := s.ReadPendingChildResults(ctx, producer, 0, 1)
	if err != nil || len(pending.Results) != 1 || pending.Results[0].ResultID != obs.ResultID {
		t.Fatalf("unknown result missing from pending page: %+v %v", pending, err)
	}
	command := seam.ChildResultPublishCommand{CommandID: "retry-publication", ProducerRevision: 1, ResultID: obs.ResultID, Parent: parent, ExpectedConfigRevision: 1}
	f := s.flight()
	f.mu.Lock()
	wakesBefore, inboxBefore := len(f.wakes), len(f.inbox)
	f.mu.Unlock()
	_, err = s.PublishChildResult(ctx, producer, command)
	var review childPublicationReviewError
	if !errors.As(err, &review) {
		t.Fatalf("uncertain publication did not hold: %v", err)
	}
	f.mu.Lock()
	wakesAfter, inboxAfter := len(f.wakes), len(f.inbox)
	f.mu.Unlock()
	if wakesAfter != wakesBefore || inboxAfter != inboxBefore {
		t.Fatal("uncertain publication activated another wake")
	}
	input, _, err := childResultInput(obs)
	if err != nil {
		t.Fatal(err)
	}
	item := seam.InboxItem{ItemID: pub.Wake.WorkOriginID, ConversationID: parent.ConversationID, Origin: seam.InboxOriginAgent,
		SourceRef: restartSourceRefPrefix + string(obs.ResultID), ChildResult: childResultDeclaration(obs.ResultID), Content: input}
	// A raw message is not committed parent evidence.
	raw, _ := json.Marshal(input)
	if _, _, err = s.transcriptFiles.AppendMessage(ctx, Message{MessageID: "raw", ConversationID: string(parent.ConversationID), Content: raw, InboxItems: []seam.InboxItem{item}}, 1, "user", "raw-op"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.legacyChildPublicationDelivered(ctx, obs, pub); err != nil || ok {
		t.Fatalf("raw message accepted as proof: %v %v", ok, err)
	}
	// Use the actual commit boundary for the same exact item.
	op, commandID, message := seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
	response := seam.TextContent("ack")
	assistant, _ := json.Marshal(response)
	result, _ := json.Marshal(seam.Result{Envelope: seam.Envelope{OperationID: op, Causal: seam.Causal{CommandID: commandID}}, ConversationID: parent.ConversationID, MessageID: message, StandingAgentID: parent.StandingAgentID, Outcome: seam.OutcomeCompleted, ReceiptID: "receipt", Response: &response})
	req := CommitRequest{ConversationID: string(parent.ConversationID), OperationID: string(op), CommandID: string(commandID), UserMessage: Message{MessageID: string(message), Content: raw, InboxItems: []seam.InboxItem{item}}, AssistantMessage: Message{MessageID: string(seam.NewOpaqueID()), Content: assistant}, Result: result, ReceiptID: "receipt", TranscriptFiles: s.transcriptFiles}
	if _, err = commitPairCore(ctx, req); err != nil {
		t.Fatal(err)
	}
	got, err = s.ClassifyRestartCandidate(ctx, candidate)
	if err != nil || got.Case != RestartDelivered || !s.ChildResultSettled(obs.ResultID) {
		t.Fatalf("exact committed item not recognized: %+v %v", got, err)
	}
	pending, err = s.ReadPendingChildResults(ctx, producer, 0, 1)
	if err != nil || len(pending.Results) != 0 {
		t.Fatalf("confirmed result remained pending: %+v %v", pending, err)
	}
	row = seam.WorkerRosterRow{WorkOriginID: origin}
	s.annotateLegacyChildDelivery(ctx, &row)
	if row.Error != nil {
		t.Fatalf("confirmed result shown unconfirmed: %+v", row.Error)
	}
	changed := obs
	changed.ReceiptID = "different-receipt"
	pub.ResultReceiptID = changed.ReceiptID
	if ok, err := s.legacyChildPublicationDelivered(ctx, changed, pub); err != nil || ok {
		t.Fatalf("different payload accepted: %v %v", ok, err)
	}
}
