package conversation

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestChildResultDestinationFollowsOnlyCommittedRollover(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "child-rollover.db"), nil)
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
	parent := standing.Target
	assertDestination := func(want seam.ConversationCoordinate, moved bool) {
		t.Helper()
		read, openErr := l.BeginRead(ctx)
		if openErr != nil {
			t.Fatal(openErr)
		}
		got, redirected, _, resolveErr := childResultDestinationTx(ctx, read, parent)
		read.Close()
		if resolveErr != nil || got != want || redirected != moved {
			t.Fatalf("destination=%+v redirected=%t want=%+v/%t err=%v", got, redirected, want, moved, resolveErr)
		}
		writer, openErr := l.BeginWrite(ctx)
		if openErr != nil {
			t.Fatal(openErr)
		}
		inbox, inboxErr := s.ResolveInboxDestinationTx(ctx, writer, parent)
		writer.Rollback()
		if inboxErr != nil || inbox != want {
			t.Fatalf("inbox destination=%+v want=%+v err=%v", inbox, want, inboxErr)
		}
	}
	assertDestination(parent, false)
	endpoint, err := s.OpenEndpoint(ctx, "child-result-rollover")
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "resume-rollover", Endpoint: endpoint}, ConversationID: parent.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	attachment := seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: resumed.Attachment.AttachmentID, AttachmentRevision: resumed.Attachment.Revision, ConversationID: parent.ConversationID}
	producer, err := s.NewWorkProducer(ctx, seam.WorkProducerIdentity{Kind: "heartbeat.occurrence", ResourceID: "pending-rollover-input",
		PrincipalID: endpoint.PrincipalID, StandingAgentID: parent.StandingAgentID, ConversationID: parent.ConversationID},
		func(context.Context, *ledger.WriteTx, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	wake, err := s.AdmitWake(ctx, producer, seam.WakeCreateCommand{CommandID: "pending-before-rollover", ProducerRevision: 1,
		Source: parent, Destination: parent, ExpectedConfigRevision: 1, Input: seam.TextContent("retained pending input")})
	if err != nil {
		t.Fatal(err)
	}
	start := seam.ContextRolloverStart{CommandID: "child-result-rollover", Attachment: attachment, ExpectedHeadID: parent.HeadID,
		ExpectedGeneration: parent.Generation, Trigger: "manual", SourceDigest: "source-digest", PreparedSession: "session", PreparedHandoff: "handoff",
		Profile: "prime", Writer: seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: string(parent.StandingAgentID)}}
	if _, err = s.BeginContextRollover(ctx, start); err != nil {
		t.Fatal(err)
	}
	// An intent alone is not authority to move a late child result.
	assertDestination(parent, false)
	commit := seam.ContextRolloverCommit{CommandID: start.CommandID, SessionMemoryRef: "session:1", HandoffMemoryRef: "handoff:1", Bootstrap: "continue from handoff"}
	if _, err = s.RetainContextRolloverHandoff(ctx, commit); err != nil {
		t.Fatal(err)
	}
	rollover, err := s.CommitContextRollover(ctx, start.CommandID)
	if err != nil {
		t.Fatal(err)
	}
	assertDestination(*rollover.Successor, true)
	// Retrying late-result publication resolves the same terminal inbox owner.
	assertDestination(*rollover.Successor, true)
	delivery, err := s.ReadInboxWake(ctx, producer, wake.WorkOriginID)
	if err != nil || delivery.Item.ItemID != wake.WorkOriginID || delivery.Item.ConversationID != rollover.Successor.ConversationID || delivery.Item.State != "pending" {
		t.Fatalf("canonical pending item was lost after rollover: %+v err=%v", delivery, err)
	}
	wrong := parent
	wrong.HeadID = "unrelated-head"
	read, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = childResultDestinationTx(ctx, read, wrong)
	read.Close()
	if err == nil {
		t.Fatal("rollover chain accepted a different captured parent head")
	}
	writer, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.ResolveInboxDestinationTx(ctx, writer, wrong)
	writer.Rollback()
	if err == nil {
		t.Fatal("inbox destination accepted a different retained parent head")
	}
	writer, err = l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	unrelated, err := createRootWithTitleSourceTx(ctx, writer, parent.StandingAgentID, "Unrelated branch", "manual")
	if err == nil {
		_, err = writer.Exec(ctx, "UPDATE conversation_inbox SET conversation_id=? WHERE item_id=?", unrelated.ConversationID, wake.WorkOriginID)
	}
	if err == nil {
		err = writer.Commit()
	}
	writer.Rollback()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ReadInboxWake(ctx, producer, wake.WorkOriginID); err == nil {
		t.Fatal("inbox reader accepted an item moved outside its committed conversation chain")
	}
}

func TestChildResultDestinationAcceptsCommittedCloseoutCoordinate(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "rollover-closeout.db"), nil)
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
	before := standing.Target
	endpoint, err := s.OpenEndpoint(ctx, "closeout-rollover")
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "resume-closeout", Endpoint: endpoint}, ConversationID: before.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	attachment := seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: resumed.Attachment.AttachmentID, AttachmentRevision: resumed.Attachment.Revision, ConversationID: before.ConversationID}
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: "closeout-op"}, CommandID: "closeout-command", ConversationID: before.ConversationID,
		ConversationHeadID: before.HeadID, ExpectedConversationGeneration: before.Generation, StandingAgentID: before.StandingAgentID,
		MessageID: "closeout-input", ReceiptID: "closeout-receipt", State: seam.AcceptanceAccepted}
	acceptedJSON, _ := json.Marshal(accepted)
	originJSON, _ := json.Marshal(struct {
		Origin   *seam.AcceptedOrigin `json:"origin"`
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}{&seam.AcceptedOrigin{AttachmentCoordinate: attachment, Kind: "local-gui"}, endpoint})
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO dispatch_intents(operation_id,command_id,conversation_id,expected_head_id,expected_generation,command_json,accepted_json,origin_json,state,active,accepted_at)
		VALUES(?,?,?,?,?,?,?,?, 'accepted',1,?)`, "closeout-op", "closeout-command", before.ConversationID, before.HeadID, before.Generation, `{}`, string(acceptedJSON), string(originJSON), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	start := seam.ContextRolloverStart{CommandID: "rollover-closeout", Attachment: attachment, ExpectedHeadID: before.HeadID, ExpectedGeneration: before.Generation,
		SourceOperationID: "closeout-op", Trigger: "manual", SourceDigest: "closeout-source", PreparedSession: "session", PreparedHandoff: "handoff", Profile: "prime",
		Writer: seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: string(before.StandingAgentID), OperationID: "closeout-op"}}
	if _, err = s.BeginContextRollover(ctx, start); err != nil {
		t.Fatal(err)
	}
	closeoutMessage := "closeout-assistant"
	closeoutHead := "closeout-head"
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err = l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO messages(message_id,conversation_id,generation,role,content_json,created_at) VALUES(?,?,?,?,?,?)`, []any{closeoutMessage, before.ConversationID, before.Generation + 1, "assistant", `{"text":"closed"}`, now}},
		{`INSERT INTO conversation_heads(conversation_id,head_id,generation,committed_at,message_id) VALUES(?,?,?,?,?)`, []any{before.ConversationID, closeoutHead, before.Generation + 1, now, closeoutMessage}},
		{`INSERT INTO operations(operation_id,command_id,conversation_id,message_id,state,accepted_at,terminal_at,config_revision) VALUES(?,?,?,?,?,?,?,?)`, []any{"closeout-op", "closeout-command", before.ConversationID, closeoutMessage, "completed", now, now, 1}},
		{`UPDATE dispatch_intents SET state='completed',active=0 WHERE operation_id=?`, []any{"closeout-op"}},
	} {
		if _, err = tx.Exec(ctx, statement.query, statement.args...); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	commit := seam.ContextRolloverCommit{CommandID: start.CommandID, SessionMemoryRef: "session:closeout", HandoffMemoryRef: "handoff:closeout", Bootstrap: "continue after closeout"}
	if _, err = s.RetainContextRolloverHandoff(ctx, commit); err != nil {
		t.Fatal(err)
	}
	rollover, err := s.CommitContextRollover(ctx, start.CommandID)
	if err != nil {
		t.Fatal(err)
	}
	closed, err := s.ReadConversationCoordinate(ctx, before.ConversationID)
	if err != nil || string(closed.HeadID) != closeoutHead || closed.Generation != before.Generation+1 {
		t.Fatalf("closed predecessor=%+v err=%v", closed, err)
	}
	for _, source := range []seam.ConversationCoordinate{before, closed} {
		read, e := l.BeginRead(ctx)
		if e != nil {
			t.Fatal(e)
		}
		got, moved, _, e := childResultDestinationTx(ctx, read, source)
		read.Close()
		if e != nil || !moved || rollover.Successor == nil || got.ConversationID != rollover.Successor.ConversationID {
			t.Fatalf("source=%+v destination=%+v moved=%t err=%v", source, got, moved, e)
		}
	}
}
