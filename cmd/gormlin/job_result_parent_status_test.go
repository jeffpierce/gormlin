package main

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// held_review B2: a held result whose parent is an ordinary chat (no work
// origin) must read as active while the conversation exists, even though the
// turn that launched the job finished long ago. Otherwise every such held
// result looks ended and is auto-dismissed before the operator can act.
func TestJobResultParentStatusPrimaryChatStaysActive(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()
	h, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	})
	store := conversation.NewStore(h, log)
	if err := store.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	route, err := store.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	reader := jobResultParentStatusReader{conversations: store}
	parent := seam.JobParent{OperationID: seam.NewOpaqueID(), Conversation: route.Target}
	status, err := reader.ReadJobResultParentStatus(ctx, parent)
	if err != nil {
		t.Fatalf("read parent status: %v", err)
	}
	if status.State != seam.JobResultParentActive {
		t.Fatalf("primary chat parent state=%q cause=%q, want active", status.State, status.Cause)
	}

	gone := seam.JobParent{OperationID: seam.NewOpaqueID(),
		Conversation: seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: route.Target.StandingAgentID}}
	status, err = reader.ReadJobResultParentStatus(ctx, gone)
	if err != nil {
		t.Fatalf("read missing parent status: %v", err)
	}
	if status.State != seam.JobResultParentConversationGone {
		t.Fatalf("missing conversation parent state=%q cause=%q, want conversation_gone", status.State, status.Cause)
	}
}
