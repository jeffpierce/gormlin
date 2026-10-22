package conversation

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestStagePinReplacementCASReplayAndResumePresentation(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "stage-pin.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := NewStore(l, nil)
	route, err := s.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	e1, err := s.OpenEndpoint(ctx, "stage-pin-host")
	if err != nil {
		t.Fatal(err)
	}
	owner := func(id string) seam.CatalogActionOwner {
		return seam.CatalogActionOwner{CommandID: seam.OpaqueID(id), Endpoint: e1}
	}
	a, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: owner("resume-a"), ConversationID: route.Target.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: owner("new-b"), StandingRouteID: route.RouteID, ExpectedRouteRevision: route.Revision, Title: "Stage B"})
	if err != nil {
		t.Fatal(err)
	}
	muted := true
	if _, err = s.SetConversationTabPreference(ctx, seam.ConversationTabPreferenceCommand{CatalogActionOwner: owner("mute-a"), AttachmentID: a.Attachment.AttachmentID, ExpectedAttachmentRevision: a.Attachment.Revision, ConversationID: a.Conversation.ConversationID, ExpectedPresentationRevision: 0, Muted: &muted}); err != nil {
		t.Fatal(err)
	}
	pinned := true
	pinA, err := s.SetConversationTabPreference(ctx, seam.ConversationTabPreferenceCommand{CatalogActionOwner: owner("pin-a"), AttachmentID: a.Attachment.AttachmentID, ExpectedAttachmentRevision: a.Attachment.Revision, ConversationID: a.Conversation.ConversationID, ExpectedPresentationRevision: 1, Pinned: &pinned})
	if err != nil || pinA.PresentationRevision != 2 || !*pinA.Pinned || !*pinA.Muted {
		t.Fatalf("pin A did not preserve mute: %+v, %v", pinA, err)
	}
	pinBCommand := seam.ConversationTabPreferenceCommand{CatalogActionOwner: owner("pin-b"), AttachmentID: b.Attachment.AttachmentID, ExpectedAttachmentRevision: b.Attachment.Revision, ConversationID: b.Conversation.ConversationID, ExpectedPresentationRevision: 0, Pinned: &pinned}
	pinB, err := s.SetConversationTabPreference(ctx, pinBCommand)
	if err != nil || len(pinB.PresentationUpdates) != 1 || pinB.PresentationUpdates[0].ConversationID != a.Conversation.ConversationID || pinB.PresentationUpdates[0].Pinned || !pinB.PresentationUpdates[0].Muted || pinB.PresentationUpdates[0].PresentationRevision != 3 {
		t.Fatalf("pin B did not replace A with its mute/revision: %+v, %v", pinB, err)
	}
	stale := false
	_, err = s.SetConversationTabPreference(ctx, seam.ConversationTabPreferenceCommand{CatalogActionOwner: owner("stale-zero"), AttachmentID: b.Attachment.AttachmentID, ExpectedAttachmentRevision: b.Attachment.Revision, ConversationID: b.Conversation.ConversationID, ExpectedPresentationRevision: 0, Pinned: &stale})
	assertCatalogCode(t, err, seam.CodeCatalogStale)
	pinAAgain, err := s.SetConversationTabPreference(ctx, seam.ConversationTabPreferenceCommand{CatalogActionOwner: owner("pin-a-again"), AttachmentID: a.Attachment.AttachmentID, ExpectedAttachmentRevision: a.Attachment.Revision, ConversationID: a.Conversation.ConversationID, ExpectedPresentationRevision: 3, Pinned: &pinned})
	if err != nil || pinAAgain.PresentationRevision != 4 || len(pinAAgain.PresentationUpdates) != 1 || pinAAgain.PresentationUpdates[0].ConversationID != b.Conversation.ConversationID || pinAAgain.PresentationUpdates[0].Pinned || pinAAgain.PresentationUpdates[0].PresentationRevision != 2 {
		t.Fatalf("pin A replacement did not produce the newer state: %+v, %v", pinAAgain, err)
	}
	replayed, err := s.SetConversationTabPreference(ctx, pinBCommand)
	if err != nil || !reflect.DeepEqual(replayed, pinB) {
		t.Fatalf("pin replay changed after newer state: %v", err)
	}
	resumed, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: owner("resume-b"), ConversationID: b.Conversation.ConversationID})
	if err != nil || resumed.Pinned == nil || *resumed.Pinned || resumed.Muted == nil || *resumed.Muted || resumed.PresentationRevision != 2 {
		t.Fatalf("Resume did not return exact current presentation: %+v, %v", resumed, err)
	}
	resumedA, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: owner("resume-a-again"), ConversationID: a.Conversation.ConversationID})
	if err != nil || resumedA.Pinned == nil || !*resumedA.Pinned || resumedA.Muted == nil || !*resumedA.Muted || resumedA.PresentationRevision != 4 {
		t.Fatalf("Resume A did not retain the newer pinned state: %+v, %v", resumedA, err)
	}

	e2, err := s.OpenEndpoint(ctx, "stage-pin-host-2")
	if err != nil {
		t.Fatal(err)
	}
	a2, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "resume-a-e2", Endpoint: e2}, ConversationID: a.Conversation.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SetConversationTabPreference(ctx, seam.ConversationTabPreferenceCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "pin-a-e2", Endpoint: e2}, AttachmentID: a2.Attachment.AttachmentID, ExpectedAttachmentRevision: a2.Attachment.Revision, ConversationID: a2.Conversation.ConversationID, ExpectedPresentationRevision: 0, Pinned: &pinned}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "resume-a-e2-again", Endpoint: e2}, ConversationID: a.Conversation.ConversationID}); err != nil || got.Pinned == nil || !*got.Pinned || got.PresentationRevision != 1 {
		t.Fatalf("second endpoint did not retain its own pin: %+v, %v", got, err)
	}
	if got, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: owner("resume-b-again"), ConversationID: b.Conversation.ConversationID}); err != nil || got.Pinned == nil || *got.Pinned || got.PresentationRevision != 2 {
		t.Fatalf("second endpoint pin changed first endpoint state: %+v, %v", got, err)
	}
}
