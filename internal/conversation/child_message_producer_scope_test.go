package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestChildMessageProducerRequiresExactParentAndPrincipal(t *testing.T) {
	ctx := context.Background()
	s, parent, other := rehomeFixture(t)
	child, err := createRootWithTitleSource(ctx, "child-agent", "Child", "manual")
	if err != nil {
		t.Fatal(err)
	}
	live.mu.Lock()
	oldPrincipal := live.principal
	principal := seam.NewOpaqueID()
	live.principal = principal
	live.mu.Unlock()
	t.Cleanup(func() { live.mu.Lock(); live.principal = oldPrincipal; live.mu.Unlock() })
	makeAccepted := func(coord seam.ConversationCoordinate, actorPrincipal seam.OpaqueID) (seam.OpaqueID, seam.AcceptedOrigin) {
		t.Helper()
		op := seam.NewOpaqueID()
		accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: op, CreatedAt: time.Now().UTC()},
			CommandID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), MessageID: seam.NewOpaqueID(),
			ConversationID: coord.ConversationID, StandingAgentID: coord.StandingAgentID, ConversationHeadID: coord.HeadID,
			ExpectedConversationGeneration: coord.Generation, State: seam.AcceptanceAccepted}
		origin := seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{
			ConversationID: coord.ConversationID, Endpoint: seam.SurfaceEndpoint{EndpointID: "fixture-endpoint", PrincipalID: actorPrincipal}}}
		raw, marshalErr := json.Marshal(accepted)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		if admitErr := admitDispatchIntent(dispatchIntent{OperationID: string(op), ConversationID: string(coord.ConversationID), AcceptedJSON: string(raw), Accepted: accepted, Origin: origin}); admitErr != nil {
			t.Fatal(admitErr)
		}
		t.Cleanup(func() { journal.mu.Lock(); delete(journal.intents, string(op)); journal.mu.Unlock() })
		return op, origin
	}
	original, _ := makeAccepted(parent, principal)
	later, laterOrigin := makeAccepted(parent, principal)
	foreignParent, _ := makeAccepted(other, principal)
	foreignPrincipal, _ := makeAccepted(parent, seam.NewOpaqueID())
	rolloverID := seam.NewOpaqueID()
	hub.mu.Lock()
	hub.rollovers[rolloverID] = &rolloverRecord{view: seam.ContextRollover{CommandID: rolloverID, Phase: "committed", Predecessor: parent, Successor: &other, SessionMemoryRef: "session", HandoffMemoryRef: "handoff", Bootstrap: "fixture"}}
	hub.rolloverOrder = append(hub.rolloverOrder, rolloverID)
	hub.bootstraps[other.ConversationID] = rolloverBootstrap{command: rolloverID, content: "fixture"}
	hub.mu.Unlock()
	t.Cleanup(func() {
		hub.mu.Lock()
		delete(hub.rollovers, rolloverID)
		delete(hub.bootstraps, other.ConversationID)
		for i, id := range hub.rolloverOrder {
			if id == rolloverID {
				hub.rolloverOrder = append(hub.rolloverOrder[:i], hub.rolloverOrder[i+1:]...)
				break
			}
		}
		hub.mu.Unlock()
	})
	lineage, err := recordedConversationPredecessors(ctx, other.ConversationID)
	if err != nil || len(lineage) != 2 || lineage[1] != parent.ConversationID {
		t.Fatalf("synthetic roster predecessor was not discovered: %v %v", lineage, err)
	}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: original, PrincipalID: principal,
		ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	originID := seam.NewOpaqueID()
	command := seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, Source: parent, Destination: parent, ChildStandingAgentID: child.StandingAgentID}
	admission := seam.ChildAdmission{SchemaVersion: seam.ChildAdmissionSchema, WorkOriginID: originID, CommandID: command.CommandID,
		OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), Producer: identity, ProducerRevision: 1,
		Source: parent, Destination: parent, Child: child, CreatedAt: time.Now().UTC()}
	if err = s.saveChildOrigin(childOriginRecord{Admission: admission, Command: canonicalChildCommandFrom(command)}); err != nil {
		t.Fatal(err)
	}
	producer, got, err := s.OpenChildMessageProducer(ctx, ctx, later, originID)
	if err != nil || producer == nil || got != identity || producer.identity != identity {
		t.Fatalf("same-parent later turn did not reopen exact producer: %+v %v", got, err)
	}
	if _, err = s.ReadChildToolCaller(ctx, ctx, later, parent.StandingAgentID, &laterOrigin); err != nil {
		t.Fatalf("valid tool caller: %v", err)
	}
	for _, op := range []seam.OpaqueID{foreignParent, foreignPrincipal} {
		if _, _, err = s.OpenChildMessageProducer(ctx, ctx, op, originID); err == nil {
			t.Fatalf("foreign caller %s gained child authority", op)
		}
	}
	changedContext := laterOrigin
	changedContext.Endpoint.PrincipalID = seam.NewOpaqueID()
	if _, err = s.ReadChildToolCaller(ctx, ctx, later, parent.StandingAgentID, &changedContext); err == nil {
		t.Fatal("tool context with a different principal was accepted")
	}
	if _, err = s.ReadChildToolCaller(ctx, ctx, later, seam.NewOpaqueID(), &laterOrigin); err == nil {
		t.Fatal("tool context with a different standing agent was accepted")
	}
	journal.mu.Lock()
	priorJSON := journal.intents[string(later)].AcceptedJSON
	inconsistent := journal.intents[string(later)].Accepted
	inconsistent.State = seam.AcceptanceRejected
	badJSON, _ := json.Marshal(inconsistent)
	journal.intents[string(later)].AcceptedJSON = string(badJSON)
	journal.mu.Unlock()
	if _, _, err = s.OpenChildMessageProducer(ctx, ctx, later, originID); err == nil {
		t.Fatal("inconsistent accepted payload was accepted")
	}
	journal.mu.Lock()
	journal.intents[string(later)].AcceptedJSON = priorJSON
	journal.mu.Unlock()
	journal.mu.Lock()
	savedLater := *journal.intents[string(later)]
	workOrigin := laterOrigin
	workOrigin.Kind = "work"
	workOrigin.Work = &seam.AcceptedWorkOrigin{WorkOriginID: seam.NewOpaqueID(), OriginOperationID: seam.NewOpaqueID(), InvocationID: seam.NewOpaqueID(), Producer: identity}
	journal.intents[string(later)].Origin = workOrigin
	journal.mu.Unlock()
	if _, _, err = s.OpenChildMessageProducer(ctx, ctx, later, originID); err != nil {
		t.Fatalf("same-parent work caller was refused: %v", err)
	}
	journal.mu.Lock()
	wrongEndpoint := workOrigin
	wrongEndpoint.Endpoint.PrincipalID = seam.NewOpaqueID()
	journal.intents[string(later)].Origin = wrongEndpoint
	journal.mu.Unlock()
	if _, _, err = s.OpenChildMessageProducer(ctx, ctx, later, originID); err == nil {
		t.Fatal("work caller with conflicting endpoint principal was accepted")
	}
	journal.mu.Lock()
	badWork := *workOrigin.Work
	badWork.Producer.PrincipalID = seam.NewOpaqueID()
	workOrigin.Work = &badWork
	journal.intents[string(later)].Origin = workOrigin
	journal.mu.Unlock()
	if _, _, err = s.OpenChildMessageProducer(ctx, ctx, later, originID); err == nil {
		t.Fatal("work caller with a foreign producer principal was accepted")
	}
	journal.mu.Lock()
	journal.intents[string(later)] = &savedLater
	journal.mu.Unlock()
	journal.mu.Lock()
	savedOriginal := *journal.intents[string(original)]
	otherIntent := *journal.intents[string(foreignParent)]
	otherAccepted := otherIntent.Accepted
	otherAccepted.OperationID = original
	otherJSON, _ := json.Marshal(otherAccepted)
	otherIntent.OperationID, otherIntent.Accepted, otherIntent.AcceptedJSON = string(original), otherAccepted, string(otherJSON)
	journal.intents[string(original)] = &otherIntent
	journal.mu.Unlock()
	if _, _, err = s.OpenChildMessageProducer(ctx, ctx, later, originID); err == nil {
		t.Fatal("reopened original producer with a different parent was accepted")
	}
	journal.mu.Lock()
	journal.intents[string(original)] = &savedOriginal
	journal.mu.Unlock()
	job, _, err := s.homes.Jobs.ReadRetained(string(originID))
	if err != nil {
		t.Fatal(err)
	}
	savedBody := append([]byte(nil), job.Body...)
	job.Body = []byte(`{"invalid":true}`)
	if err = s.homes.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.OpenChildMessageProducer(ctx, ctx, later, originID); err == nil {
		t.Fatal("unreadable retained identity was accepted")
	}
	job.Body = savedBody
	if err = s.homes.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	journal.mu.Lock()
	delete(journal.intents, string(original))
	journal.mu.Unlock()
	root := s.homes.Files.Root()
	reopenedHomes, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	reopened := NewStore(reopenedHomes, nil)
	if err = reopened.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	_, _, err = reopened.OpenChildMessageProducer(ctx, ctx, later, originID)
	var unavailable seam.TypedError
	if !errors.As(err, &unavailable) || unavailable.UnderlyingCause.Type != "message_operation_not_in_process" {
		t.Fatalf("cold missing original operation did not remain unavailable: %v", err)
	}
	reopened.settleChildJob(originID, "done", "")
	if err = reopenedHomes.Jobs.Archive(string(originID)); err != nil {
		t.Fatal(err)
	}
	if _, _, err = reopened.OpenChildMessageProducer(ctx, ctx, later, originID); err == nil {
		t.Fatal("archived child was silently treated as active")
	}
}
