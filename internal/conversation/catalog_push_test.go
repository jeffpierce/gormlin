package conversation

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// statePushProbe records every (topic, scope) the owner pushes.
type statePushProbe struct {
	mu     sync.Mutex
	pushes []string
}

func (p *statePushProbe) Changed(topic seam.StateTopic, scope string, _ int64) {
	p.mu.Lock()
	p.pushes = append(p.pushes, string(topic)+"|"+scope)
	p.mu.Unlock()
}

func (p *statePushProbe) count(topic seam.StateTopic, scope string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, got := range p.pushes {
		if got == string(topic)+"|"+scope {
			n++
		}
	}
	return n
}

func (p *statePushProbe) reset() {
	p.mu.Lock()
	p.pushes = nil
	p.mu.Unlock()
}

// expectPush fails when change did not push (topic, scope) at least once.
func expectPush(t *testing.T, p *statePushProbe, what string, topic seam.StateTopic, scope string, change func()) {
	t.Helper()
	p.reset()
	change()
	if p.count(topic, scope) == 0 {
		t.Fatalf("%s did not push %s scope %q; pushes: %v", what, topic, scope, p.pushes)
	}
}

// The sidebar list re-reads only on conversation.catalog, so every change to what the list shows must push it:
// a new conversation, a rename, a derived title, lineage, a new Main, archive, delete, unarchive, a rollover successor.
func TestCatalogChangesPushCatalogTopic(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	probe := &statePushProbe{}
	s.SetStateChangeSink(probe)
	global := seam.StateScopeGlobal
	topic := seam.StateTopicConversationCatalog

	expectPush(t, probe, "a catalog action's revision bump", topic, global, func() {
		if err := bumpCatalogRevision(ctx); err != nil {
			t.Fatal(err)
		}
	})
	expectPush(t, probe, "a new conversation (any creator)", topic, global, func() {
		if _, err := createRootWithTitleSource(ctx, "agent", "Fresh", "pending"); err != nil {
			t.Fatal(err)
		}
	})
	expectPush(t, probe, "a title derived from the first message", topic, global, func() {
		fresh, err := createRootWithTitleSource(ctx, "agent", "New conversation", "pending")
		if err != nil {
			t.Fatal(err)
		}
		probe.reset() // only the derive step is under test
		if changed, err := setPendingInputTitle(ctx, fresh.ConversationID, seam.TextContent("Plan the move")); err != nil || !changed {
			t.Fatalf("derive title: %v %v", changed, err)
		}
	})
	expectPush(t, probe, "lineage set", topic, global, func() {
		if err := setConversationLineage(ctx, from.ConversationID, from.ConversationID, "", ""); err != nil {
			t.Fatal(err)
		}
	})
	expectPush(t, probe, "a standing route retarget (which conversation is Main)", topic, global, func() {
		if _, _, err := hub.setRoute(ctx, "agent:catalog-push", from.ConversationID); err != nil {
			t.Fatal(err)
		}
	})
	// The archive below is of a Main, whose route move pushes on its own; this one is nobody's Main, so only the
	// archive's own bump can tell the list (it was lost once when the archive body moved files).
	expectPush(t, probe, "archive of a conversation that is nobody's Main", topic, global, func() {
		plain, err := createRootWithTitleSource(ctx, "agent", "Not a Main", "pending")
		if err != nil {
			t.Fatal(err)
		}
		probe.reset() // only the archive is under test
		if _, err := s.ArchiveConversation(ctx, seam.ConversationArchiveCommand{ConversationID: plain.ConversationID, By: "operator"}); err != nil {
			t.Fatal(err)
		}
	})
	expectPush(t, probe, "archive", topic, global, func() {
		if _, err := s.ArchiveConversation(ctx, seam.ConversationArchiveCommand{ConversationID: from.ConversationID, By: "operator"}); err != nil {
			t.Fatal(err)
		}
	})
	expectPush(t, probe, "unarchive", topic, global, func() {
		if _, err := s.UnarchiveConversation(ctx, seam.ConversationArchiveCommand{ConversationID: from.ConversationID, By: "operator"}); err != nil {
			t.Fatal(err)
		}
	})
	expectPush(t, probe, "delete", topic, global, func() {
		if _, err := s.DeleteConversation(ctx, seam.ConversationArchiveCommand{ConversationID: from.ConversationID, By: "operator"}); err != nil {
			t.Fatal(err)
		}
	})
}

// The rollover successor is a listed conversation only once the commit finishes: the list must hear it, both on the
// first commit and on a retry that finishes a half-made successor.
func TestRolloverCommitPushesCatalog(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	id := rolloverGateIntent(from)
	probe := &statePushProbe{}
	s.SetStateChangeSink(probe)
	topic, global := seam.StateTopicConversationCatalog, seam.StateScopeGlobal

	expectPush(t, probe, "rollover commit", topic, global, func() {
		if _, err := s.CommitContextRollover(ctx, id); err != nil {
			t.Fatal(err)
		}
	})
	expectPush(t, probe, "repeat rollover commit", topic, global, func() {
		if _, err := s.CommitContextRollover(ctx, id); err != nil {
			t.Fatal(err)
		}
	})
}

// The old tab's context panel shows the closeout-failed cause from its activity read (same family as 207).
func TestRolloverPreparationCausePushesPredecessorActivity(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	id := seam.NewOpaqueID()
	hub.mu.Lock()
	hub.rollovers[id] = &rolloverRecord{view: seam.ContextRollover{CommandID: id, Phase: "started", Predecessor: from}, preparing: true}
	hub.rolloverOrder = append(hub.rolloverOrder, id)
	hub.mu.Unlock()
	probe := &statePushProbe{}
	s.SetStateChangeSink(probe)
	activity, scope := seam.StateTopicConversationActivity, string(from.ConversationID)

	// A closeout that cannot be saved (a child capture for its operation is still pending) sets the cause.
	root, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	source := seam.NewOpaqueID()
	pending := &pendingChildCapture{root: root, originalOp: source}
	childCapturePending.Lock()
	childCapturePending.origins["catalog-push-test"] = pending
	childCapturePending.Unlock()
	if err = s.finishRolloverPreparation(ctx, id, source); err == nil {
		t.Fatal("the closeout saved while a capture was pending; this fixture cannot force the failure")
	}
	childCapturePending.Lock()
	delete(childCapturePending.origins, "catalog-push-test")
	childCapturePending.Unlock()
	if probe.count(activity, scope) == 0 {
		t.Fatalf("setting the closeout cause did not push the predecessor's activity; pushes: %v", probe.pushes)
	}
	hub.mu.Lock()
	cause := hub.rollovers[id].view.Cause
	hub.mu.Unlock()
	if cause == "" {
		t.Fatal("the failed closeout left no cause")
	}

	// The retry that saves it clears the cause: that is a change too.
	probe.reset()
	if err = s.finishRolloverPreparation(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	if probe.count(activity, scope) == 0 {
		t.Fatalf("clearing the closeout cause did not push the predecessor's activity; pushes: %v", probe.pushes)
	}
}

// The context panel reads checkpoints from the conversation's activity push.
func TestCheckpointWritesPushActivity(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	op := seam.NewOpaqueID()
	journal.mu.Lock()
	journal.intents[string(op)] = &dispatchIntent{OperationID: string(op), ConversationID: string(from.ConversationID),
		ExpectedHeadID: string(from.HeadID), ExpectedGeneration: int64(from.Generation), CommandJSON: "{}", State: "running", Active: true,
		Accepted: seam.Accepted{State: seam.AcceptanceAccepted, ConversationID: from.ConversationID,
			Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: op}, ReceiptID: seam.NewOpaqueID(), MessageID: seam.NewOpaqueID()},
		Origin: seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: from.ConversationID,
			Endpoint: seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: seam.NewOpaqueID()}}}}
	journal.mu.Unlock()
	t.Cleanup(func() { journal.mu.Lock(); delete(journal.intents, string(op)); journal.mu.Unlock() })
	target := seam.ContextCheckpointTarget{ConversationID: from.ConversationID, HeadID: from.HeadID, Generation: from.Generation, OperationID: op}
	probe := &statePushProbe{}
	s.SetStateChangeSink(probe)
	activity, scope := seam.StateTopicConversationActivity, string(from.ConversationID)

	expectPush(t, probe, "a saved context summary", activity, scope, func() {
		cp := seam.ContextCheckpoint{ID: seam.NewOpaqueID(), ConversationID: from.ConversationID, CoveredHeadID: from.HeadID,
			CoveredGeneration: from.Generation, CreatedByOperationID: op, Summary: "so far", CreatedAt: time.Now().UTC()}
		if err := s.SaveContextCheckpoint(ctx, target, cp); err != nil {
			t.Fatal(err)
		}
	})
	expectPush(t, probe, "a saved native checkpoint", activity, scope, func() {
		cp := seam.NativeContextCheckpoint{ID: seam.NewOpaqueID(), ConversationID: from.ConversationID, HeadID: from.HeadID,
			Generation: from.Generation, CreatedByOperationID: op, CreatedAt: time.Now().UTC()}
		if err := s.SaveNativeContextCheckpoint(ctx, target, cp); err != nil {
			t.Fatal(err)
		}
	})
}
