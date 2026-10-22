package conversation

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestContextRolloverDurablyMintsSuccessorAndMovesPendingInbox(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "rollover.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := NewStore(l, nil)
	standing, err := s.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := s.OpenEndpoint(ctx, "host-test")
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "resume-test", Endpoint: endpoint}, ConversationID: standing.Target.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	attachment := seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: resumed.Attachment.AttachmentID, AttachmentRevision: resumed.Attachment.Revision, ConversationID: resumed.Conversation.ConversationID}
	choice := seam.RouteModelIntent{AccountID: "account-a", RouteInstanceID: "route-a", RouteTypeID: "codex", CredentialReference: "credential-a", BillingLaneID: "payer-a", VendorModelID: "codex-mini-latest", ExecutionMode: seam.ExecutionModeOrdinary}
	if _, err = s.SetConversationModelChoice(ctx, seam.SetConversationModelChoiceCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "rollover-choice", Endpoint: endpoint}, AttachmentID: attachment.AttachmentID, ExpectedAttachmentRevision: attachment.AttachmentRevision, ConversationID: attachment.ConversationID, RouteModel: choice}); err != nil {
		t.Fatal(err)
	}
	pending, err := s.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: attachment, ItemID: "pending-original", Content: seam.TextContent("please continue"), Mode: "accumulate"})
	if err != nil {
		t.Fatal(err)
	}
	before, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var originalSend string
	if err = before.QueryRow(ctx, "SELECT send_json FROM conversation_inbox WHERE item_id=?", pending.ItemID).Scan(&originalSend); err != nil {
		before.Close()
		t.Fatal(err)
	}
	before.Close()
	start := seam.ContextRolloverStart{CommandID: "rollover-1", Attachment: attachment, ExpectedHeadID: standing.Target.HeadID, ExpectedGeneration: standing.Target.Generation, Trigger: "manual", SourceDigest: "source-digest-1", PreparedSession: "session body", PreparedHandoff: "handoff body", Profile: "prime", Writer: seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: string(standing.Target.StandingAgentID)}}
	intent, err := s.BeginContextRollover(ctx, start)
	if err != nil {
		t.Fatal(err)
	}
	if intent.Phase != "started" {
		t.Fatalf("begin minted instead of recording intent: %+v", intent)
	}
	if visible, err := s.ReadContextSuccessor(ctx, standing.Target.ConversationID); err != nil || visible.CommandID != start.CommandID || visible.Phase != "started" || visible.Successor != nil {
		t.Fatalf("pending rollover is not visible to inbox owner: %+v %v", visible, err)
	}
	if _, err = s.BeginContextRollover(ctx, start); err != nil {
		t.Fatalf("exact begin replay failed: %v", err)
	}
	read, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var convCount int
	if err = read.QueryRow(ctx, "SELECT count(*) FROM conversations").Scan(&convCount); err != nil {
		read.Close()
		t.Fatal(err)
	}
	read.Close()
	if convCount != 1 {
		t.Fatalf("begin created a conversation: %d", convCount)
	}
	commit := seam.ContextRolloverCommit{CommandID: start.CommandID, SessionMemoryRef: "sessions:12", HandoffMemoryRef: "handoff:19", Bootstrap: "resume from handoff 19; prior session 12"}
	if _, err = s.RetainContextRolloverHandoff(ctx, commit); err != nil {
		t.Fatal(err)
	}
	result, err := s.CommitContextRollover(ctx, start.CommandID)
	if err != nil {
		t.Fatal(err)
	}
	if result.Phase != "committed" || result.Successor == nil || result.Successor.ConversationID == standing.Target.ConversationID || result.Successor.StandingAgentID != standing.Target.StandingAgentID || result.Successor.Generation != 0 || result.Predecessor.HeadID != standing.Target.HeadID {
		t.Fatalf("successor/predecessor coordinates are wrong: %+v", result)
	}
	if got, err := s.ReadContextBootstrap(ctx, result.Successor.ConversationID); err != nil || got != commit.Bootstrap {
		t.Fatalf("successor bootstrap mismatch: %q %v", got, err)
	}
	if got, err := s.ReadContextBootstrap(ctx, "ordinary-conversation"); err != nil || got != "" {
		t.Fatalf("ordinary conversation bootstrap lookup should be empty without error: %q %v", got, err)
	}
	if linked, err := s.ReadContextSuccessor(ctx, standing.Target.ConversationID); err != nil || linked.Successor == nil || linked.Successor.ConversationID != result.Successor.ConversationID {
		t.Fatalf("durable successor link missing: %+v %v", linked, err)
	}
	var movedPrincipal, movedConversation, movedSend string
	check, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = check.QueryRow(ctx, "SELECT principal_id,conversation_id,send_json FROM conversation_inbox WHERE item_id=?", pending.ItemID).Scan(&movedPrincipal, &movedConversation, &movedSend); err != nil {
		check.Close()
		t.Fatal(err)
	}
	if movedPrincipal != string(endpoint.PrincipalID) || movedConversation != string(result.Successor.ConversationID) || movedSend != originalSend {
		t.Fatalf("pending inbox identity, send payload, or owner changed: principal=%s conversation=%s send=%q", movedPrincipal, movedConversation, movedSend)
	}
	var sourceChoice, successorChoice string
	if err = check.QueryRow(ctx, "SELECT choice_json FROM conversation_model_choices WHERE conversation_id=?", string(standing.Target.ConversationID)).Scan(&sourceChoice); err != nil {
		t.Fatal(err)
	}
	if err = check.QueryRow(ctx, "SELECT choice_json FROM conversation_model_choices WHERE conversation_id=?", string(result.Successor.ConversationID)).Scan(&successorChoice); err != nil {
		t.Fatal(err)
	}
	if sourceChoice != successorChoice {
		t.Fatalf("successor did not preserve the exact saved payer/model selection: source=%s successor=%s", sourceChoice, successorChoice)
	}
	check.Close()
	if replay, err := s.CommitContextRollover(ctx, start.CommandID); err != nil || replay.Successor.ConversationID != result.Successor.ConversationID {
		t.Fatalf("commit replay minted a different successor: %+v %v", replay, err)
	}
	pendingRollovers, err := s.ListPendingContextRollovers(ctx)
	if err != nil || len(pendingRollovers) != 0 {
		t.Fatalf("committed rollover remains pending: %+v %v", pendingRollovers, err)
	}
}
