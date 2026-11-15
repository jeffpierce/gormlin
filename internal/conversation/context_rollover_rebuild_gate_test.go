package conversation

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRolloverRebuildHonorsSuccessorLifecycle(t *testing.T) {
	dir := t.TempDir()
	h, err := homes.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	if err := s.EnableTranscriptFiles(filepath.Join(dir, "transcripts")); err != nil {
		t.Fatal(err)
	}
	parent, err := createRootWithTitleSource(context.Background(), "agent", "Parent", "manual")
	if err != nil {
		t.Fatal(err)
	}
	successor := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: parent.StandingAgentID, HeadID: seam.NewOpaqueID()}
	fact := rolloverFact{View: seam.ContextRollover{CommandID: seam.NewOpaqueID(), Phase: "committed", Predecessor: parent, Successor: &successor, UpdatedAt: time.Now().UTC()}, Title: "continued", TitleSource: "manual"}
	if err := s.transcriptFiles.AppendFact(context.Background(), string(successor.ConversationID), factRollover, fact); err != nil {
		t.Fatal(err)
	}
	lease, err := s.homes.ConversationLifecycle().Acquire(context.Background(), string(successor.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.rebuildCommittedRollovers(ctx, s.transcriptFiles) }()
	select {
	case err := <-done:
		lease.Release()
		t.Fatalf("rebuild escaped held lifecycle lease: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	err = <-done
	lease.Release()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("rebuild cancellation: %v", err)
	}
	var root ConversationRoot
	if found, err := s.transcriptFiles.ReadFact(context.Background(), string(successor.ConversationID), factRoot, &root); err != nil || found {
		t.Fatalf("cancelled rebuild wrote successor root: found=%v err=%v", found, err)
	}
	if err := s.rebuildCommittedRollovers(context.Background(), s.transcriptFiles); err != nil {
		t.Fatal(err)
	}
	if found, err := s.transcriptFiles.ReadFact(context.Background(), string(successor.ConversationID), factRoot, &root); err != nil || !found || root.StandingAgentID != string(parent.StandingAgentID) {
		t.Fatalf("rebuild retry root: found=%v root=%+v err=%v", found, root, err)
	}
}
