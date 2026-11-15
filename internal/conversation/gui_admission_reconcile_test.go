package conversation

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func guiResumeFixture(t *testing.T) (*Store, context.Context, seam.SendCommand, seam.Accepted, seam.InboxStartHold, seam.MessageCommandReservation) {
	t.Helper()
	s, target, cmd := inboxStartHoldFixture(t)
	cmd.StandingAgentID, cmd.ConversationHeadID, cmd.ExpectedConversationGeneration = target.StandingAgentID, target.HeadID, target.Generation
	ctx, hold, err := s.ReserveInboxStart(context.Background(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	ctx, reservation, err := s.ReserveMessageCommand(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	op := seam.NewOpaqueID()
	if err = hold.BindOperation(op); err != nil {
		t.Fatal(err)
	}
	if err = reservation.BindOperation(op); err != nil {
		t.Fatal(err)
	}
	accepted := seam.Accepted{Envelope: seam.Envelope{OperationID: op, ConfigRevision: seam.ConfigRevisionInt(1), CreatedAt: time.Now().UTC()}, CommandID: cmd.CommandID, ConversationID: cmd.ConversationID, StandingAgentID: cmd.StandingAgentID, ConversationHeadID: cmd.ConversationHeadID, ExpectedConversationGeneration: cmd.ExpectedConversationGeneration, MessageID: cmd.MessageID, ReceiptID: seam.NewOpaqueID(), State: seam.AcceptanceAccepted}
	if err = s.BeginDispatch(ctx, cmd, accepted); err != nil {
		t.Fatal(err)
	}
	reservation.Finish(false)
	t.Cleanup(func() { reservation.Finish(true) })
	return s, ctx, cmd, accepted, hold, reservation
}

type guiResumePanicContext struct{ context.Context }

func (c guiResumePanicContext) Err() error {
	pcs := make([]uintptr, 12)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		frame, more := frames.Next()
		if strings.HasSuffix(frame.Function, "(*TranscriptFiles).AppendAdmission") {
			panic("synthetic admission panic")
		}
		if !more {
			break
		}
	}
	return c.Context.Err()
}

func TestGUIAdmissionReconcilePanicRetainsExactClaim(t *testing.T) {
	s, ctx, cmd, accepted, _, reservation := guiResumeFixture(t)
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected synthetic panic")
			}
		}()
		_ = s.ReconcileInboxStartAdmission(guiResumePanicContext{ctx}, cmd, accepted, reservation)
	}()
	if reservation.EffectState(accepted.OperationID) != "possible_effect" {
		t.Fatal("panic discarded uncertain command owner")
	}
	if err := s.ReconcileInboxStartAdmission(ctx, cmd, accepted, reservation); err != nil {
		t.Fatalf("exact retry after panic: %v", err)
	}
}

func TestGUIAdmissionReconcileRefusesChangedHeldItem(t *testing.T) {
	s, ctx, cmd, accepted, _, reservation := guiResumeFixture(t)
	f := s.flight()
	f.mu.Lock()
	f.inbox[cmd.InboxItems[0]].item.Content = seam.TextContent("changed after hold")
	f.mu.Unlock()
	if err := s.ReconcileInboxStartAdmission(ctx, cmd, accepted, reservation); err == nil {
		t.Fatal("changed held content was accepted")
	}
	if reservation.EffectState(accepted.OperationID) != "possible_effect" {
		t.Fatal("changed hold discarded uncertain command owner")
	}
}

func TestGUIAdmissionReconcilePreservesTornAndArchivedEvidence(t *testing.T) {
	for _, mode := range []string{"torn", "archived"} {
		t.Run(mode, func(t *testing.T) {
			s, ctx, cmd, accepted, _, reservation := guiResumeFixture(t)
			active, _, err := s.transcriptFiles.path(string(cmd.ConversationID))
			if err != nil {
				t.Fatal(err)
			}
			path := active
			if mode == "torn" {
				f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = f.WriteString("{\"kind\":"); err != nil {
					t.Fatal(err)
				}
				if err = f.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				path, err = s.transcriptFiles.archivePath(string(cmd.ConversationID))
				if err != nil {
					t.Fatal(err)
				}
				if err = s.transcriptFiles.moveToArchive(string(cmd.ConversationID)); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.ReconcileInboxStartAdmission(ctx, cmd, accepted, reservation); err == nil {
				t.Fatal("unqualified retained history was accepted")
			}
			after, err := os.ReadFile(path)
			if err != nil || string(after) != string(before) {
				t.Fatalf("retained evidence changed: %v", err)
			}
			if mode == "archived" {
				if _, err = os.Stat(active); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("active transcript recreated: %v", err)
				}
			}
		})
	}
}

func TestGUIAdmissionReconcileExactAndTransferredRetry(t *testing.T) {
	s, ctx, cmd, accepted, hold, reservation := guiResumeFixture(t)
	changed := accepted
	changed.ReceiptID = seam.NewOpaqueID()
	if err := s.ReconcileInboxStartAdmission(ctx, cmd, changed, reservation); err == nil {
		t.Fatal("changed acceptance was admitted")
	}
	previous := stateSink.Load()
	sink := &workResumeReentrySink{s: s, conversation: cmd.ConversationID, results: make(chan error, 16)}
	s.SetStateChangeSink(sink)
	defer stateSink.Store(previous)
	if err := s.ReconcileInboxStartAdmission(ctx, cmd, accepted, reservation); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-sink.results:
		if err != nil {
			t.Fatalf("notification reentered while owner held: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing deferred notification")
	}
	if err := hold.TransferAccepted(accepted.OperationID); err != nil {
		t.Fatal(err)
	}
	if err := s.ReconcileInboxStartAdmission(ctx, cmd, accepted, reservation); err != nil {
		t.Fatalf("retry after transfer: %v", err)
	}
	if err := hold.TransferAccepted(accepted.OperationID); err != nil {
		t.Fatalf("transfer retry: %v", err)
	}
}
