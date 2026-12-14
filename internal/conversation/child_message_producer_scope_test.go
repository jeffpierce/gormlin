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
	unrelated, err := createRootWithTitleSource(ctx, parent.StandingAgentID, "Unrelated", "manual")
	if err != nil {
		t.Fatal(err)
	}
	unrelatedCaller, _ := makeAccepted(unrelated, principal)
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
	for _, caller := range []seam.OpaqueID{later, foreignParent} {
		status, readErr := s.ReadScopedChildStatus(ctx, caller, parent.StandingAgentID, originID)
		if readErr != nil || status.Admission.Producer != identity || status.Archived {
			t.Fatalf("status lacked the exact retained owner: %+v %v", status, readErr)
		}
	}
	for _, caller := range []seam.OpaqueID{unrelatedCaller, foreignPrincipal} {
		status, readErr := s.ReadScopedChildStatus(ctx, caller, parent.StandingAgentID, originID)
		var typed seam.TypedError
		if !errors.As(readErr, &typed) || typed.Code != seam.CodeConversationMissing || status.Admission.WorkOriginID != "" {
			t.Fatalf("foreign status exposed assignment: %+v %v", status, readErr)
		}
	}

	t.Run("status observes the actual current invocation", func(t *testing.T) {
		op, _ := makeAccepted(child, principal)
		journal.mu.Lock()
		intent := journal.intents[string(op)]
		intent.CommandJSON, intent.State, intent.Active = "{}", "accepted", true
		accepted := intent.Accepted
		journal.mu.Unlock()
		invocation := seam.WorkInvocation{InvocationID: seam.NewOpaqueID(), WorkOriginID: originID, Sequence: 1,
			Command: seam.WorkDispatchCommand{WorkOriginID: originID, Target: child}, Accepted: accepted}
		recordWorkInvocation(workInvocationStored{Invocation: invocation, OperationID: string(op)})
		t.Cleanup(func() {
			work.mu.Lock()
			delete(work.invocations, originID)
			work.mu.Unlock()
		})
		status, readErr := s.ReadScopedChildStatus(ctx, later, parent.StandingAgentID, originID)
		current := status.Execution.Invocation
		if readErr != nil || current == nil || current.Accepted.OperationID != op || !current.Active {
			t.Fatalf("status did not return the journal's current invocation: %+v %v", status, readErr)
		}
	})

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
	if _, err = s.ReadChildToolCaller(ctx, ctx, later, seam.NewOpaqueID(), &laterOrigin); err == nil {
		t.Fatal("tool context with a different standing agent was accepted")
	}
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
	producer, got, err = reopened.OpenChildMessageProducer(ctx, ctx, later, originID)
	if err != nil || producer == nil || got != identity {
		t.Fatalf("cold retained child did not address its saved owner: %+v %v", got, err)
	}
	reopened.settleChildJob(originID, "done", "")
	job, _, err = reopenedHomes.Jobs.ReadRetained(string(originID))
	if err != nil {
		t.Fatal(err)
	}
	var retained childOriginRecord
	if err = json.Unmarshal(job.Body, &retained); err != nil {
		t.Fatal(err)
	}
	retained.Results = []seam.ChildResultObservation{{
		SchemaVersion: seam.ChildResultSchema, ResultID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), ResultSequence: 1,
		ChildWorkOriginID: originID, Producer: identity, Child: child, Parent: parent,
		Outcome: seam.OutcomeCompleted, Source: seam.ChildResultSource{
			Kind: childSourceProvider, OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(),
		},
	}}
	job.Body, err = json.Marshal(retained)
	if err != nil {
		t.Fatal(err)
	}
	if err = reopenedHomes.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	cold, err := reopened.ReadScopedChildStatus(ctx, later, parent.StandingAgentID, originID)
	if err != nil || cold.Archived || cold.Execution.Invocation != nil || cold.RetainedResult == nil ||
		cold.RetainedResult.ResultID != retained.Results[0].ResultID || len(cold.Sources.Sources) != 1 {
		t.Fatalf("cold status did not read the retained result: %+v %v", cold, err)
	}
	if err = reopenedHomes.Jobs.Archive(string(originID)); err != nil {
		t.Fatal(err)
	}
	archivedStatus, err := reopened.ReadScopedChildStatus(ctx, later, parent.StandingAgentID, originID)
	if err != nil || !archivedStatus.Archived || archivedStatus.Execution.Invocation != nil || archivedStatus.RetainedResult == nil {
		t.Fatalf("archived status did not retain read access: %+v %v", archivedStatus, err)
	}
	if _, _, err = reopened.OpenChildMessageProducer(ctx, ctx, later, originID); err == nil {
		t.Fatal("archived child was silently treated as active")
	}
}
