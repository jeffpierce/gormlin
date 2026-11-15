package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type quietRetryFixture struct {
	store       *Store
	homes       *homes.Homes
	state       *childState
	producer    *WorkProducer
	command     seam.ChildResultPublishCommand
	observation seam.ChildResultObservation
	quiet       childQuietResult
	attempt     jobfiles.Job
}

func prepareQuietRetryFixture(t *testing.T) quietRetryFixture {
	t.Helper()
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	parent := seam.ConversationCoordinate{ConversationID: "parent-quiet", StandingAgentID: "parent-agent", HeadID: "parent-head"}
	child := seam.ConversationCoordinate{ConversationID: "child-quiet", StandingAgentID: "child-agent", HeadID: "child-head"}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource-quiet", PrincipalID: "principal-quiet", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	origin := seam.OpaqueID("origin-quiet")
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: "result-quiet", ReceiptID: "result-receipt-quiet", ResultSequence: 1,
		ChildWorkOriginID: origin, Producer: identity, Child: child, Parent: parent, Outcome: seam.OutcomeCompleted,
		Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: "operation-quiet", ReceiptID: "source-quiet"}, CreatedAt: time.Now().UTC()}
	rec := childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin, Producer: identity, Child: child, Destination: parent}, Results: []seam.ChildResultObservation{obs}}
	body, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: string(origin), Kind: childJobKind, State: jobfiles.StateDone, Body: body}); err != nil {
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
	cmd, err := canonicalizeChildPublication(seam.ChildResultPublishCommand{CommandID: "publish-quiet", ProducerRevision: 1, ResultID: obs.ResultID, Parent: parent, ExpectedConfigRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	quiet := childQuietResult{ChildWorkOriginID: origin, ResultID: obs.ResultID, ReceiptID: "quiet-receipt", Reason: quietReasonBusy, CreatedAt: time.Now().UTC()}
	if err = holdQuietPublication(st, h.Jobs, identity, cmd, obs, quiet); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { releaseQuietPublication(st, obs.ResultID) })
	release, err := h.Jobs.RetainAuthority()
	if err != nil {
		t.Fatal(err)
	}
	pin, err := h.Jobs.BeginFinalization(string(origin))
	if err != nil {
		release()
		t.Fatal(err)
	}
	if err = attachQuietAuthority(st, obs.ResultID, pin, release); err != nil {
		pin.Close()
		release()
		t.Fatal(err)
	}
	old, _, err := h.Jobs.ReadRetained(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	rec.Quiet = append(rec.Quiet, quiet)
	next := old
	next.Body, err = json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	next = jobfiles.PrepareActiveReplacement(next)
	if err = prepareQuietAttempt(st, obs.ResultID, next); err != nil {
		t.Fatal(err)
	}
	var notify func()
	matched, attempted, err := h.Jobs.ReplaceActiveIfUnchangedPinned(ctx, old, next, pin, &notify)
	if notify != nil {
		notify()
	}
	if err != nil || !matched || !attempted {
		t.Fatalf("seed exact attempt: matched=%v attempted=%v err=%v", matched, attempted, err)
	}
	return quietRetryFixture{s, h, st, producer, cmd, obs, quiet, next}
}

func TestQuietPublicationRecoversExactSavedAttempt(t *testing.T) {
	f := prepareQuietRetryFixture(t)
	ctx := context.Background()
	changed := f.command
	changed.CommandID = "changed-quiet"
	if _, err := f.store.PublishChildResult(ctx, f.producer, changed); err == nil {
		t.Fatal("changed command recovered saved attempt")
	}
	got, err := f.store.PublishChildResult(ctx, f.producer, f.command)
	if err != nil || got.ReceiptID != f.quiet.ReceiptID || got.ResultID != f.observation.ResultID || got.Wake.WorkOriginID != "" {
		t.Fatalf("exact quiet retry: %+v %v", got, err)
	}
}

func TestQuietPublicationRejectsInterveningWriteAfterAttempt(t *testing.T) {
	f := prepareQuietRetryFixture(t)
	changed := f.attempt
	changed.Cause = "intervening update"
	if err := f.homes.Jobs.Write(changed); err != nil {
		t.Fatal(err)
	}
	// Restore the same bytes to model ABA after the tracked writer revision.
	if err := f.homes.Files.WriteJSON("jobs/"+string(f.observation.ChildWorkOriginID)+".json", f.attempt); err != nil {
		t.Fatal(err)
	}
	if got, err := f.store.PublishChildResult(context.Background(), f.producer, f.command); err == nil || got.ReceiptID != "" {
		t.Fatalf("intervening writer was hidden by restored bytes: %+v %v", got, err)
	}
	f.state.mu.Lock()
	_, projected := f.state.quiet[f.observation.ResultID]
	f.state.mu.Unlock()
	if projected {
		t.Fatal("stale quiet attempt was projected")
	}
}

func TestQuietPublicationRecoversAfterOriginalStoreCloses(t *testing.T) {
	f := prepareQuietRetryFixture(t)
	root := f.homes.Files.Root()
	if err := f.homes.Jobs.Close(); err != nil {
		t.Fatalf("close original wrapper: %v", err)
	}
	reopened, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(reopened, nil)
	producer, err := s.NewWorkProducer(context.Background(), f.observation.Producer, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.PublishChildResult(context.Background(), producer, f.command)
	if err != nil || got.ReceiptID != f.quiet.ReceiptID {
		t.Fatalf("same-authority reopened owner lost quiet receipt: %+v %v", got, err)
	}
}

func TestQuietPendingDescendantHoldsParentPublication(t *testing.T) {
	f := prepareQuietRetryFixture(t)
	obs := f.observation
	obs.ResultID, obs.ReceiptID, obs.ChildWorkOriginID = "parent-result", "parent-receipt", "parent-origin"
	obs.Child = f.observation.Parent
	obs.Source.OperationID, obs.Source.ReceiptID = "parent-op", "parent-source"
	rec := childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: obs.ChildWorkOriginID, Producer: obs.Producer, Child: obs.Child, Destination: obs.Parent}, Results: []seam.ChildResultObservation{obs}}
	body, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.homes.Jobs.Write(jobfiles.Job{ID: string(obs.ChildWorkOriginID), Kind: childJobKind, State: jobfiles.StateDone, Body: body}); err != nil {
		t.Fatal(err)
	}
	f.state.mu.Lock()
	f.state.origins[obs.ChildWorkOriginID] = rec
	f.state.results[obs.ResultID] = obs
	f.state.mu.Unlock()
	cmd := f.command
	cmd.CommandID, cmd.ResultID = "parent-publish", obs.ResultID
	_, err = f.store.PublishChildResult(context.Background(), f.producer, cmd)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "child_quiet_descendant_unconfirmed" {
		t.Fatalf("parent publication did not expose pending descendant: %v", err)
	}
}
