package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func retainedStopWake(t *testing.T, s *Store, target seam.ConversationCoordinate) (*WorkProducer, seam.WakeStopCommand) {
	t.Helper()
	wake := rehomeWake(t, s, target)
	producer, err := s.NewWorkProducer(context.Background(), wake.Producer, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return producer, seam.WakeStopCommand{CommandID: seam.NewOpaqueID(), WakeWorkOriginID: wake.WorkOriginID, ProducerRevision: 1}
}

func assertWakeStopCause(t *testing.T, err error, cause string) {
	t.Helper()
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != cause {
		t.Fatalf("expected %s, got %v", cause, err)
	}
	t.Logf("typed result: %s / %s", typed.Code, cause)
}

func assertWakeWithdrawn(t *testing.T, s *Store, producer *WorkProducer, cmd seam.WakeStopCommand) {
	t.Helper()
	view, err := s.ReadInboxWake(context.Background(), producer, cmd.WakeWorkOriginID)
	if err != nil || view.Item.State != "removed" || view.Item.Cause != "source_withdrawn" || view.Item.Revision != 2 || view.Item.OperationID != "" {
		t.Fatalf("refreshed wake: %+v, %v", view, err)
	}
}

func assertWakeStopReceipt(t *testing.T, s *Store, producer *WorkProducer, cmd seam.WakeStopCommand, first seam.WakeStopReply) {
	t.Helper()
	ctx := context.Background()
	read, readErr := s.ReadWakeStop(ctx, producer, cmd.WakeWorkOriginID)
	repeat, repeatErr := s.StopWake(ctx, producer, cmd)
	if first.Disposition != "stopped" || first.Stop == nil || read == nil || repeat.Stop == nil ||
		readErr != nil || repeatErr != nil || *first.Stop != *read || *read != *repeat.Stop {
		t.Fatalf("stop=%+v read=%+v (%v) repeat=%+v (%v)", first, read, readErr, repeat, repeatErr)
	}
	t.Logf("wake %s refreshed removed/source_withdrawn; repeat and read returned receipt %s", cmd.WakeWorkOriginID, read.ReceiptID)
}

func TestWakeStopDuringHeldEdit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, from, sibling := rehomeFixture(t)
	unaffected, err := createRootWithTitleSource(ctx, "agent", "Unaffected", "manual")
	if err != nil {
		t.Fatal(err)
	}
	adapter := &interruptWitnessAdapter{started: make(chan interruptWitnessTurn, 8), exit: ctx}
	a := messageStopWitnessAuthority(t, s, adapter)
	endpoint, err := s.OpenEndpoint(ctx, "desktop")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.CloseEndpoint(context.Background(), endpoint) }()
	startTurn := func(c seam.ConversationCoordinate) (seam.AttachmentCoordinate, interruptWitnessTurn, <-chan seam.Result) {
		t.Helper()
		if _, err := openAttachment(ctx, endpoint, c.ConversationID); err != nil {
			t.Fatal(err)
		}
		coord, err := s.CurrentSendAttachment(ctx, endpoint, c.ConversationID)
		if err != nil {
			t.Fatal(err)
		}
		sink := &stopWitnessSink{results: make(chan seam.Result, 1)}
		_, err = a.Send(ctx, seam.SendCommand{Envelope: seam.Envelope{SchemaVersion: seam.SchemaSendCommand},
			CommandID: seam.NewOpaqueID(), MessageID: seam.NewOpaqueID(), MessageGeneration: seam.FirstMessageGeneration,
			ConversationID: c.ConversationID, ConversationHeadID: c.HeadID, StandingAgentID: c.StandingAgentID,
			ExpectedConversationGeneration: int(c.Generation), ModelBindingID: "binding", ExecutionMode: seam.ExecutionModeOrdinary,
			Input: seam.TextContent("held turn"), Origin: &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: coord}}, sink)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case turn := <-adapter.started:
			if turn.command.ConversationID != c.ConversationID {
				t.Fatalf("unexpected dispatch to %s", turn.command.ConversationID)
			}
			return coord, turn, sink.results
		case <-time.After(5 * time.Second):
			t.Fatal("provider did not start")
			return coord, interruptWitnessTurn{}, nil
		}
	}
	siblingCoord, running, siblingResult := startTurn(sibling)
	_, distinct, distinctResult := startTurn(unaffected)
	producer, stop := retainedStopWake(t, s, from)
	plainProducer, plainWake := rehomeOrdinaryWake(t, s, from)
	plainStop := seam.WakeStopCommand{CommandID: seam.NewOpaqueID(), WakeWorkOriginID: plainWake.WorkOriginID, ProducerRevision: 1}
	entered, release := make(chan struct{}), make(chan struct{})
	restore := holdSiblingInboxSync(t, s, from.ConversationID, entered, release)
	defer restore()
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	editDone := make(chan error, 1)
	go func() {
		cmd := seam.InboxMutation{AttachmentCoordinate: localGateCommand(from.ConversationID).AttachmentCoordinate,
			ItemID: stop.WakeWorkOriginID, ExpectedRevision: 1, Content: seam.TextContent("edited")}
		_, err := s.EditInbox(ctx, cmd, false)
		editDone <- err
	}()
	select {
	case <-entered:
	case err := <-editDone:
		t.Fatalf("edit exited before fsync: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("edit did not reach fsync")
	}
	type reply struct {
		out seam.WakeStopReply
		err error
	}
	retained := make(chan reply, 1)
	start := time.Now()
	go func() {
		out, err := s.StopWake(ctx, producer, stop)
		retained <- reply{out, err}
	}()
	waitClaimCondition(t, func() bool {
		row, _ := s.ReadInboxItem(stop.WakeWorkOriginID)
		return row.State == "removed"
	})
	t.Logf("exact retained wake withdrawn while its edit fsync was held after %s", time.Since(start))
	assertWakeWithdrawn(t, s, producer, stop)
	_, err = s.StopWake(ctx, producer, stop)
	assertWakeStopCause(t, err, "wake_stop_recording")
	if saved, err := s.ReadWakeStop(ctx, producer, stop.WakeWorkOriginID); saved != nil || err != nil {
		t.Fatalf("unfinished write exposed receipt %v, %v", saved, err)
	}
	plain := make(chan reply, 1)
	go func() {
		out, err := s.StopWake(ctx, plainProducer, plainStop)
		plain <- reply{out, err}
	}()
	select {
	case result := <-plain:
		if result.err != nil {
			t.Fatal(result.err)
		}
		assertWakeWithdrawn(t, s, plainProducer, plainStop)
		assertWakeStopReceipt(t, s, plainProducer, plainStop, result.out)
	case <-time.After(time.Second):
		t.Fatal("ordinary wake stop blocked behind held fsync")
	}

	send := make(chan error, 1)
	go func() {
		_, err := a.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: siblingCoord, ExactTarget: true,
			ItemID: seam.NewOpaqueID(), Content: seam.TextContent("replacement"), Mode: "interrupt"})
		send <- err
	}()
	select {
	case <-running.ctx.Done():
		t.Logf("sibling Send now signalled its live adapter before edit fsync release at %s", time.Since(start))
	case <-time.After(time.Second):
		t.Fatal("sibling provider was not signalled")
	}
	if distinct.ctx.Err() != nil {
		t.Fatal("unrelated provider was interrupted")
	}
	unblock()
	assertWakeStopCause(t, <-editDone, "inbox_batch_changed")
	result := <-retained
	if result.err != nil {
		t.Fatal(result.err)
	}
	assertWakeWithdrawn(t, s, producer, stop)
	assertWakeStopReceipt(t, s, producer, stop, result.out)
	facts, err := s.strictInboxClaimHistory(ctx, from.ConversationID, goalWakeFactName)
	if err != nil {
		t.Fatal(err)
	}
	withdrawals := 0
	for _, raw := range facts {
		var fact goalWakeFact
		if err := json.Unmarshal(raw, &fact); err != nil {
			t.Fatal(err)
		}
		if fact.ItemID == stop.WakeWorkOriginID && fact.Phase == "superseded" {
			withdrawals++
		}
	}
	if withdrawals != 1 {
		t.Fatalf("edit and stop wrote %d recovery withdrawals, want one", withdrawals)
	}
	if err := <-send; err != nil {
		t.Fatal(err)
	}
	close(running.release)
	close(distinct.release)
	for _, terminal := range []<-chan seam.Result{siblingResult, distinctResult} {
		select {
		case <-terminal:
		case <-time.After(5 * time.Second):
			t.Fatal("adapter did not finish")
		}
	}
	select {
	case replacement := <-adapter.started:
		if replacement.command.ConversationID != sibling.ConversationID {
			t.Fatalf("replacement dispatched to %s", replacement.command.ConversationID)
		}
		close(replacement.release)
	case <-time.After(5 * time.Second):
		t.Fatal("queued replacement did not reach the sibling provider")
	}
}

func TestWakeStopWriteFailureRecovery(t *testing.T) {
	for _, uncertain := range []bool{false, true} {
		name := "write_failure"
		if uncertain {
			name = "panicked_write"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s, from, _ := rehomeFixture(t)
			producer, cmd := retainedStopWake(t, s, from)
			diskErr := errors.New("injected transcript write failure")
			previous := transcriptFileWrite
			defer func() { transcriptFileWrite = previous }()
			transcriptFileWrite = func(file *os.File, body []byte) (int, error) {
				if uncertain {
					// Lose the outcome after issuing the real write. Close the
					// test handle before panicking so Windows can clean up.
					_, writeErr := previous(file, body)
					if err := errors.Join(writeErr, file.Close()); err != nil {
						panic(err)
					}
					panic(diskErr)
				}
				return 0, diskErr
			}
			if uncertain {
				func() {
					defer func() {
						if recover() != diskErr {
							t.Error("writer panic did not propagate")
						}
					}()
					_, _ = s.StopWake(ctx, producer, cmd)
				}()
			} else {
				_, err := s.StopWake(ctx, producer, cmd)
				assertWakeStopCause(t, err, "wake_stop_write_failed")
				if !errors.Is(err, diskErr) {
					t.Fatalf("storage cause lost: %v", err)
				}
			}
			assertWakeWithdrawn(t, s, producer, cmd)
			if receipt, err := s.ReadWakeStop(ctx, producer, cmd.WakeWorkOriginID); receipt != nil || err != nil {
				t.Fatalf("unconfirmed receipt: %+v %v", receipt, err)
			}
			f := s.flight()
			f.mu.Lock()
			original := f.wakes[cmd.WakeWorkOriginID].stopping.receipt
			f.mu.Unlock()
			writes := 0
			transcriptFileWrite = func(file *os.File, body []byte) (int, error) {
				writes++
				return previous(file, body)
			}
			reply, err := s.StopWake(ctx, producer, cmd)
			if uncertain {
				assertWakeStopCause(t, err, "wake_stop_write_unknown")
				newCommand := cmd
				newCommand.CommandID = seam.NewOpaqueID()
				_, err := s.StopWake(ctx, producer, newCommand)
				assertWakeStopCause(t, err, "wake_stop_write_unknown")
				if writes != 0 {
					t.Fatal("an uncertain write was replayed")
				}
				return
			}
			if err != nil || reply.Stop == nil || *reply.Stop != original {
				t.Fatalf("retry did not preserve exact receipt: %+v %v", reply, err)
			}
			assertWakeStopReceipt(t, s, producer, cmd, reply)
			if writes != 1 {
				t.Fatalf("recovery wrote %d facts, want one", writes)
			}
		})
	}
}
