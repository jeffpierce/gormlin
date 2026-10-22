package conversation

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Local SQLite support for the frozen action/CAS wire. Packaged two-tab
// behavior and provider isolation still require the operator witness.
func TestCatalogActionsKeepRouteHeadAndAttachmentIndependent(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "catalog.db"), nil)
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
	a := route.Target
	e1, err := s.OpenEndpoint(ctx, "host-one")
	if err != nil {
		t.Fatal(err)
	}
	e2, err := s.OpenEndpoint(ctx, "host-two")
	if err != nil {
		t.Fatal(err)
	}
	if e1.PrincipalID != e2.PrincipalID || e1.EndpointID == e2.EndpointID {
		t.Fatal("endpoint/principal identity collapsed")
	}
	owner := func(id seam.OpaqueID) seam.CatalogActionOwner {
		return seam.CatalogActionOwner{CommandID: id, Endpoint: e1}
	}
	opened, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: owner("open-a"), ConversationID: a.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	// An old or missing UI route revision must not prevent a new Main chat.
	newCommand := seam.NewConversationCommand{CatalogActionOwner: owner("new-b"), StandingRouteID: route.RouteID, ExpectedRouteRevision: 0, Title: "Synthetic B"}
	b, err := s.NewConversation(ctx, newCommand)
	if err != nil {
		t.Fatal(err)
	}
	if b.Conversation.ConversationID == a.ConversationID || b.Attachment.AttachmentID == opened.Attachment.AttachmentID || b.StandingRoute.Revision != route.Revision+1 {
		t.Fatal("New did not create independent conversation/tab")
	}
	aCoordinate := seam.AttachmentCoordinate{Endpoint: e1, AttachmentID: opened.Attachment.AttachmentID, AttachmentRevision: 1, ConversationID: a.ConversationID}
	if _, err = s.ValidateAttachment(ctx, aCoordinate); err != nil {
		t.Fatalf("New closed old attachment: %v", err)
	}
	replayCommand := newCommand
	replayCommand.ExpectedRouteRevision = 999 // A newer catalog read cannot turn a retry into another root.
	replayed, err := s.NewConversation(ctx, replayCommand)
	if err != nil || !reflect.DeepEqual(replayed, b) {
		t.Fatalf("exact stale-revision retry was not idempotent: %v", err)
	}
	newCommand.Title = "Changed request"
	_, err = s.NewConversation(ctx, newCommand)
	assertCatalogCode(t, err, seam.CodeConversationActionConflict)
	newCommand.CommandID = "stale-new"
	newCommand.StandingRouteID = "a-different-route"
	_, err = s.NewConversation(ctx, newCommand)
	assertCatalogCode(t, err, seam.CodeStandingRouteStale)
	resumed, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: owner("resume-a"), ConversationID: a.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	if resumed.StandingRoute.Target.ConversationID != b.Conversation.ConversationID || resumed.Attachment.AttachmentID != opened.Attachment.AttachmentID {
		t.Fatal("Resume changed Main or did not reuse attachment")
	}
	promote := seam.PromoteConversationCommand{CatalogActionOwner: owner("promote-a"), StandingRouteID: route.RouteID, ExpectedRouteRevision: b.StandingRoute.Revision, ConversationID: a.ConversationID, ExpectedHeadID: a.HeadID, ExpectedConversationGeneration: a.Generation}
	promoted, err := s.PromoteConversation(ctx, promote)
	if err != nil {
		t.Fatal(err)
	}
	if promoted.Attachment != nil || promoted.StandingRoute.Target != a {
		t.Fatal("Promote changed attachment or head")
	}
	promote.CommandID, promote.ExpectedRouteRevision = "promote-same", promoted.StandingRoute.Revision
	noOp, err := s.PromoteConversation(ctx, promote)
	if err != nil || noOp.StandingRoute.Revision != promoted.StandingRoute.Revision || noOp.CatalogRevision != promoted.CatalogRevision {
		t.Fatalf("no-op promote inflated revisions: %v", err)
	}
	firstPage, err := s.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 1})
	if err != nil || firstPage.NextCursor == nil {
		t.Fatalf("missing catalog page: %v", err)
	}
	lastPage, err := s.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 1, Cursor: *firstPage.NextCursor})
	if err != nil || len(lastPage.Conversations) != 1 || lastPage.Conversations[0].ConversationID == firstPage.Conversations[0].ConversationID {
		t.Fatalf("bad catalog continuation: %v", err)
	}
	response := seam.TextContent("Synthetic answer")
	rec := seam.Receipt{Envelope: seam.Envelope{OperationID: "reply-op"}, ReceiptID: "reply-receipt", CommandID: "reply-command", Outcome: seam.OutcomeCompleted}
	result := seam.Result{Envelope: seam.Envelope{OperationID: "reply-op"}, ConversationID: a.ConversationID, ConversationHeadID: a.HeadID, ConversationGeneration: a.Generation, MessageID: "reply-message", Outcome: seam.OutcomeCompleted, Response: &response}
	if _, err = s.CommitCompleted(ctx, result, rec, seam.TextContent("Synthetic question")); err != nil {
		t.Fatal(err)
	}
	_, err = s.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 1, Cursor: *firstPage.NextCursor})
	assertCatalogCode(t, err, seam.CodeCatalogStale)
	now, err := s.QueryConversations(ctx, seam.ConversationCatalogQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if now.Revision != firstPage.Revision+1 || now.StandingRoute.Revision != promoted.StandingRoute.Revision || now.StandingRoute.Target.Generation != 1 {
		t.Fatal("head commit did not independently advance catalog")
	}
	detach := seam.DetachConversationCommand{CatalogActionOwner: owner("close-a"), AttachmentID: opened.Attachment.AttachmentID, ExpectedAttachmentRevision: 1}
	closed, err := s.DetachConversation(ctx, detach)
	if err != nil || !closed.Attachment.Closed {
		t.Fatalf("detach failed: %v", err)
	}
	_, err = s.ValidateAttachment(ctx, aCoordinate)
	assertCatalogCode(t, err, seam.CodeAttachmentStale)
	reopened, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: owner("reopen-a"), ConversationID: a.ConversationID})
	if err != nil || reopened.Attachment.AttachmentID == opened.Attachment.AttachmentID {
		t.Fatalf("closed attachment identity reused: %v", err)
	}
	aCoordinate.AttachmentID = reopened.Attachment.AttachmentID
	aCoordinate.Endpoint = e2
	_, err = s.ValidateAttachment(ctx, aCoordinate)
	assertCatalogCode(t, err, seam.CodeAttachmentStale)
	if err = s.CloseEndpoint(ctx, e1); err != nil {
		t.Fatal(err)
	}
	if err = s.CloseEndpoint(ctx, e1); err != nil {
		t.Fatal(err)
	}
	_, err = s.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "other-host", Endpoint: e2}, ConversationID: a.ConversationID})
	if err != nil {
		t.Fatalf("closing endpoint affected sibling host: %v", err)
	}
	standing, err := s.EnsureStandingMain(ctx)
	if err != nil || standing.ConversationID != a.ConversationID {
		t.Fatalf("multi-conversation main resolution failed: %v", err)
	}
}

func TestPromoteRebasesExactTargetAndObservationReplay(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "promote.db"), nil)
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
	endpoint, err := s.OpenEndpoint(ctx, "promote-host")
	if err != nil {
		t.Fatal(err)
	}
	owner := func(id seam.OpaqueID) seam.CatalogActionOwner {
		return seam.CatalogActionOwner{CommandID: id, Endpoint: endpoint}
	}
	a := route.Target
	b, err := s.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: owner("new-b"), StandingRouteID: route.RouteID, ExpectedRouteRevision: route.Revision, Title: "B"})
	if err != nil {
		t.Fatal(err)
	}
	command := seam.PromoteConversationCommand{CatalogActionOwner: owner("promote-a"), StandingRouteID: route.RouteID,
		ExpectedRouteRevision: route.Revision, ConversationID: a.ConversationID, ExpectedHeadID: "old-head-observation", ExpectedConversationGeneration: -1}
	result, err := s.PromoteConversation(ctx, command)
	if err != nil || result.StandingRoute.Target.ConversationID != a.ConversationID || result.Conversation != a {
		t.Fatalf("stale observations blocked exact promotion intent: reply=%+v err=%v", result, err)
	}
	command.ExpectedRouteRevision = result.StandingRoute.Revision
	command.ExpectedHeadID = result.Conversation.HeadID
	command.ExpectedConversationGeneration = result.Conversation.Generation
	replayed, err := s.PromoteConversation(ctx, command)
	if err != nil || !reflect.DeepEqual(replayed, result) {
		t.Fatalf("refreshed observations changed exact promote replay: err=%v", err)
	}
	if b.Conversation.ConversationID == a.ConversationID {
		t.Fatal("fixture did not create an independent target")
	}
}

func assertCatalogCode(t *testing.T, err error, code seam.Code) {
	t.Helper()
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != code {
		t.Fatalf("error = %v, want %s", err, code)
	}
}
