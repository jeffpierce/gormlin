package conversation

import (
	"context"
	"errors"
	"os"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestInboxSettlementWriterAllowsExactSiblingInterrupt(t *testing.T) {
	s, from, target := rehomeFixture(t)
	ctx, shutdown := context.WithCancel(context.Background())
	defer shutdown()
	adapter := &interruptWitnessAdapter{started: make(chan interruptWitnessTurn, 8), exit: ctx}
	a := messageStopWitnessAuthority(t, s, adapter)
	endpoint, err := s.OpenEndpoint(ctx, "desktop")
	if err != nil {
		t.Fatal(err)
	}
	defer s.CloseEndpoint(context.Background(), endpoint)
	start := func(c seam.ConversationCoordinate) (seam.AttachmentCoordinate, seam.OpaqueID, interruptWitnessTurn) {
		t.Helper()
		if _, err := openAttachment(ctx, endpoint, c.ConversationID); err != nil {
			t.Fatal(err)
		}
		coord, err := s.CurrentSendAttachment(ctx, endpoint, c.ConversationID)
		if err != nil {
			t.Fatal(err)
		}
		cmd := seam.SendCommand{CommandID: seam.NewOpaqueID(), MessageID: seam.NewOpaqueID(),
			ConversationID: c.ConversationID, ConversationHeadID: c.HeadID, StandingAgentID: c.StandingAgentID,
			ExpectedConversationGeneration: int(c.Generation), MessageGeneration: seam.FirstMessageGeneration,
			ModelBindingID: "binding", ExecutionMode: seam.ExecutionModeOrdinary, Input: seam.TextContent("live turn"),
			Origin: &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: coord}}
		cmd.SchemaVersion = seam.SchemaSendCommand
		accepted, err := a.Send(ctx, cmd, &stopWitnessSink{results: make(chan seam.Result, 1)})
		if err != nil {
			t.Fatal(err)
		}
		select {
		case turn := <-adapter.started:
			if turn.command.ConversationID != c.ConversationID {
				t.Fatalf("wrong provider context: %s", turn.command.ConversationID)
			}
			return coord, accepted.OperationID, turn
		case <-time.After(5 * time.Second):
			t.Fatal("provider context never started")
			return coord, "", interruptWitnessTurn{}
		}
	}
	fromCoord, operation, sibling := start(from)
	targetCoord, targetOperation, targetTurn := start(target)
	item, err := s.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: fromCoord, ItemID: seam.NewOpaqueID(),
		Content: seam.TextContent("correction"), Mode: "accumulate"})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.PrepareInboxSteer(ctx, from.ConversationID, operation, item.ItemID); err != nil || !ok {
		t.Fatalf("prepare: %t %v", ok, err)
	}
	ids := []seam.OpaqueID{item.ItemID}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	restore := holdSiblingInboxSync(t, s, from.ConversationID, entered, release)
	defer restore()
	defer unblock()
	done := make(chan error, 1)
	go func() {
		done <- s.FinishInbox(ctx, ids, operation, seam.InboxStateFailed, "provider_handoff_unconfirmed")
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("settlement returned before fsync: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("settlement did not enter fsync")
	}
	sendDone := make(chan error, 1)
	at := time.Now()
	go func() {
		_, err := a.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: targetCoord, ExactTarget: true, ItemID: seam.NewOpaqueID(),
			Content: seam.TextContent("interrupt"), Mode: "interrupt"})
		sendDone <- err
	}()
	select {
	case <-targetTurn.ctx.Done():
		t.Logf("exact sibling operation %s cancelled in %s before settlement fsync release", targetOperation, time.Since(at))
	case <-time.After(time.Second):
		t.Fatal("exact sibling operation remained live behind settlement fsync")
	}
	if sibling.ctx.Err() != nil {
		t.Fatal("settlement conversation's provider was also cancelled")
	}
	rows, err := s.ListInbox(ctx, fromCoord)
	if err != nil || len(rows) != 1 || rows[0].State != seam.InboxStatePreparing {
		t.Fatalf("uncommitted inbox refresh: %+v %v", rows, err)
	}
	var typed seam.TypedError
	if err := s.FinishInbox(ctx, ids, operation, seam.InboxStateFailed, "provider_handoff_unconfirmed"); !errors.As(err, &typed) ||
		typed.UnderlyingCause.Type != "inbox_already_claimed" {
		t.Fatalf("duplicate while writer held: %v", err)
	}
	if err := s.BindInboxAttempt(ctx, ids, operation, seam.NewOpaqueID()); !errors.As(err, &typed) ||
		typed.UnderlyingCause.Type != "inbox_already_claimed" {
		t.Fatalf("different attempt while writer held: %v", err)
	}
	unblock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-sendDone; err != nil {
		t.Fatal(err)
	}
	if err := s.FinishInbox(ctx, ids, operation, seam.InboxStateFailed, "provider_handoff_unconfirmed"); err != nil {
		t.Fatal(err)
	}
	rows, err = s.ListInbox(ctx, fromCoord)
	if err != nil || len(rows) != 1 || rows[0].State != seam.InboxStateFailed ||
		rows[0].OperationID != operation || rows[0].Cause != "provider_handoff_unconfirmed" || rows[0].Revision != item.Revision+2 {
		t.Fatalf("settled inbox refresh: %+v %v", rows, err)
	}
	s.transcriptFiles.dropOpen(string(from.ConversationID))
	assertInboxQueueFactCount(t, s, from.ConversationID, item.ItemID, 2)
	if sibling.ctx.Err() != nil {
		t.Fatal("settlement conversation's sibling provider lost its live context")
	}
	t.Log("reopened transcript has one queue and one settle fact; refresh preserved handoff uncertainty and sibling stayed live")
}

func TestInboxSettlementRetryPreservesWorkingHistory(t *testing.T) {
	ctx := context.Background()
	s, target, cmd := inboxSteerFixture(t)
	files, conversation := s.transcriptFiles, string(target.ConversationID)
	pair := historyTurn(target.ConversationID, 1)
	if _, err := files.AppendCopiedMessages(ctx, conversation, pair); err != nil {
		t.Fatal(err)
	}
	if err := files.AppendFact(ctx, conversation, factHead, makeHead(conversation, "previous-head", 1, pair[1].MessageID, time.Now())); err != nil {
		t.Fatal(err)
	}
	readCommitted := func() historySnapshot {
		t.Helper()
		history, err := files.captureHistory(ctx, seam.ConversationAttachment{ConversationID: target.ConversationID}, historyCursor{}, nil, false)
		if err != nil || len(history.groups) != 1 || history.coordinate.Generation != 1 {
			t.Fatalf("committed transcript: %+v %v", history.coordinate, err)
		}
		return history
	}
	before := readCommitted()
	id, op := cmd.InboxItems[0], seam.NewOpaqueID()
	for _, turn := range []seam.WorkingTurn{
		{Sequence: 1, Role: seam.WorkingTurnUser, Content: seam.TextContent("previous input")},
		{Sequence: 2, Role: seam.WorkingTurnUser, Content: seam.TextContent("correction"),
			ControlLinks: []seam.WorkingTurnControlLink{{InboxItemID: id}}},
	} {
		if err := insertWorkingTurn(ctx, op, turn); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { work.mu.Lock(); delete(work.turns, op); work.mu.Unlock() }()
	if ok, err := s.PrepareInboxSteer(ctx, target.ConversationID, op, id); err != nil || !ok {
		t.Fatalf("prepare: %t %v", ok, err)
	}
	f := s.flight()
	f.mu.Lock()
	f.inbox[id].item.Sequence = 2 // tool-round fixture with preceding history
	f.mu.Unlock()
	injected := errors.New("settlement disk write failed")
	previous := transcriptFileWrite
	transcriptFileWrite = func(*os.File, []byte) (int, error) { return 0, injected }
	defer func() { transcriptFileWrite = previous }()
	finish := func() error {
		return s.FinishInbox(ctx, []seam.OpaqueID{id}, op, seam.InboxStateFailed, "provider_refused")
	}
	var appendErr *TranscriptAppendError
	if err := finish(); !errors.Is(err, injected) || !errors.As(err, &appendErr) || appendErr.MayHaveWritten {
		t.Fatalf("definite write failure: %v", err)
	}
	if item, _ := s.ReadInboxItem(id); item.State != seam.InboxStatePreparing {
		t.Fatalf("failed storage changed item: %+v", item)
	}
	checkWorking := func(want int) {
		t.Helper()
		work.mu.Lock()
		defer work.mu.Unlock()
		turns := work.turns[op]
		if len(turns) != want || turns[0].turn.Content.Blocks[0].Text != "previous input" {
			t.Fatalf("working history: %+v", turns)
		}
	}
	checkWorking(2)
	transcriptFileWrite = previous
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	checkWorking(1)
	s.transcriptFiles.dropOpen(string(target.ConversationID))
	assertInboxQueueFactCount(t, s, target.ConversationID, id, 2)
	after := readCommitted()
	if after.coordinate != before.coordinate || !reflect.DeepEqual(after.groups, before.groups) {
		t.Fatal("retry changed the earlier committed transcript segment")
	}
	t.Log("definite append error retained the working sequence; successful retry removed only the linked turn and wrote one settle fact")
}
