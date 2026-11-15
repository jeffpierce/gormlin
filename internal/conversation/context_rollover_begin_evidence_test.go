package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestBeginRolloverRequiresKnownPredecessorEvidence(t *testing.T) {
	ctx := context.Background()
	s, from, unrelated := rehomeFixture(t)
	endpoint := seam.SurfaceEndpoint{EndpointID: "local-fixture", PrincipalID: "fixture"}
	attachment, err := openAttachment(ctx, endpoint, from.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		live.mu.Lock()
		delete(live.attachments, attachment.AttachmentID)
		live.mu.Unlock()
	})
	start := seam.ContextRolloverStart{CommandID: seam.NewOpaqueID(),
		Attachment:     seam.AttachmentCoordinate{AttachmentID: attachment.AttachmentID, ConversationID: from.ConversationID, Endpoint: endpoint},
		ExpectedHeadID: from.HeadID, ExpectedGeneration: from.Generation, Trigger: "manual", PreparedSession: "session", PreparedHandoff: "handoff", Scope: &seam.PalaceBootstrapScope{}}
	hub.mu.Lock()
	oldErrors, oldScan := hub.rolloverErrors, hub.rolloverScanErr
	hub.rolloverErrors = make(map[seam.OpaqueID]error)
	hub.rolloverScanErr = errors.New("synthetic global retained evidence failure")
	hub.mu.Unlock()
	t.Cleanup(func() {
		hub.mu.Lock()
		hub.rolloverErrors, hub.rolloverScanErr = oldErrors, oldScan
		delete(hub.rollovers, start.CommandID)
		for i, id := range hub.rolloverOrder {
			if id == start.CommandID {
				hub.rolloverOrder = append(hub.rolloverOrder[:i], hub.rolloverOrder[i+1:]...)
				break
			}
		}
		hub.mu.Unlock()
	})
	assertUnavailable := func() {
		t.Helper()
		if _, err := s.BeginContextRollover(ctx, start); err == nil {
			t.Fatal("unknown predecessor evidence admitted a new rollover")
		}
		hub.mu.Lock()
		_, minted := hub.rollovers[start.CommandID]
		hub.mu.Unlock()
		if minted {
			t.Fatal("an intent was minted despite unknown predecessor evidence")
		}
	}
	assertUnavailable()
	hub.mu.Lock()
	hub.rolloverScanErr = nil
	hub.rolloverErrors[from.ConversationID] = errors.New("synthetic scoped evidence failure")
	hub.mu.Unlock()
	assertUnavailable()
	hub.mu.Lock()
	delete(hub.rolloverErrors, from.ConversationID)
	hub.rolloverErrors[unrelated.ConversationID] = errors.New("unrelated scoped failure")
	hub.mu.Unlock()
	view, err := s.BeginContextRollover(ctx, start)
	if err != nil || view.CommandID != start.CommandID {
		t.Fatalf("unrelated scoped failure blocked known predecessor: %+v %v", view, err)
	}
	hub.mu.Lock()
	hub.rolloverScanErr = errors.New("synthetic later global failure")
	hub.mu.Unlock()
	replayed, err := s.BeginContextRollover(ctx, start)
	if err != nil || replayed.CommandID != view.CommandID {
		t.Fatalf("exact admitted command did not replay: %+v %v", replayed, err)
	}
	changed := start
	changed.PreparedHandoff = "different"
	if _, err = s.BeginContextRollover(ctx, changed); err == nil {
		t.Fatal("changed request reused an existing command")
	}
}
