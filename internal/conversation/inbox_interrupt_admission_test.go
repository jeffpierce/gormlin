package conversation

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type interruptWitnessTurn struct {
	command seam.SendCommand
	ctx     context.Context
	release chan struct{}
}

type interruptWitnessAdapter struct {
	started chan interruptWitnessTurn
	exit    context.Context
}

func (*interruptWitnessAdapter) BindingID() seam.OpaqueID { return "binding" }

func (a *interruptWitnessAdapter) Dispatch(ctx context.Context, req seam.DispatchRequest, _ seam.StreamSink) (seam.DispatchOutcome, error) {
	turn := interruptWitnessTurn{command: req.Command, ctx: ctx, release: make(chan struct{})}
	a.started <- turn
	select {
	case <-turn.release:
		return seam.DispatchOutcome{}, ctx.Err()
	case <-a.exit.Done():
		return seam.DispatchOutcome{}, a.exit.Err()
	}
}

func TestExactSendNowSignalsWhileLifecycleWriterIsHeld(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "queue_saved"
		if fail {
			name = "writer_wait_cancelled"
		}
		t.Run(name, func(t *testing.T) {
			s, from, other := rehomeFixture(t)
			ctx, shutdown := context.WithCancel(context.Background())
			adapter := &interruptWitnessAdapter{started: make(chan interruptWitnessTurn, 8), exit: ctx}
			a := messageStopWitnessAuthority(t, s, adapter)

			endpoint, err := s.OpenEndpoint(ctx, "desktop")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.CloseEndpoint(context.Background(), endpoint) })
			t.Cleanup(shutdown)
			attach := func(id seam.OpaqueID) seam.AttachmentCoordinate {
				t.Helper()
				if _, err := openAttachment(ctx, endpoint, id); err != nil {
					t.Fatal(err)
				}
				coord, err := s.CurrentSendAttachment(ctx, endpoint, id)
				if err != nil {
					t.Fatal(err)
				}
				return coord
			}
			fromAttachment, otherAttachment := attach(from.ConversationID), attach(other.ConversationID)
			retainedID := seam.NewOpaqueID()
			if err := appendInboxQueuedContext(ctx, s.transcriptFiles, seam.InboxItem{ItemID: retainedID,
				ConversationID: from.ConversationID, Origin: "operator", Content: seam.TextContent("from the previous host")}); err != nil {
				t.Fatal(err)
			}
			// Reopen from disk without putting the earlier item in processFlight.
			s.transcriptFiles.dropOpen(string(from.ConversationID))
			awaitTurn := func(id seam.OpaqueID) interruptWitnessTurn {
				t.Helper()
				select {
				case turn := <-adapter.started:
					if turn.command.ConversationID != id {
						t.Fatalf("dispatch reached %s, wanted %s", turn.command.ConversationID, id)
					}
					return turn
				case <-time.After(5 * time.Second):
					t.Fatalf("no live provider context for %s", id)
					return interruptWitnessTurn{}
				}
			}
			startTurn := func(c seam.ConversationCoordinate, coord seam.AttachmentCoordinate) (seam.OpaqueID, interruptWitnessTurn, <-chan seam.Result) {
				t.Helper()
				sink := &stopWitnessSink{results: make(chan seam.Result, 1)}
				command := seam.SendCommand{
					CommandID: seam.NewOpaqueID(), MessageID: seam.NewOpaqueID(),
					ConversationID: c.ConversationID, ConversationHeadID: c.HeadID, StandingAgentID: c.StandingAgentID,
					ExpectedConversationGeneration: int(c.Generation), MessageGeneration: seam.FirstMessageGeneration,
					ModelBindingID: "binding", ExecutionMode: seam.ExecutionModeOrdinary, Input: seam.TextContent("first turn"),
					Origin: &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: coord},
				}
				command.SchemaVersion = seam.SchemaSendCommand
				accepted, err := a.Send(ctx, command, sink)
				if err != nil {
					t.Fatal(err)
				}
				return accepted.OperationID, awaitTurn(c.ConversationID), sink.results
			}
			original, running, terminal := startTurn(from, fromAttachment)
			_, distinct, _ := startTurn(other, otherAttachment)
			cmd := seam.InboxSubmit{AttachmentCoordinate: fromAttachment, ExactTarget: true, ItemID: seam.NewOpaqueID(),
				Content: seam.TextContent("replacement"), Mode: "interrupt"}
			assertLive := func(turn interruptWitnessTurn, label string) {
				t.Helper()
				if err := turn.ctx.Err(); err != nil {
					t.Fatalf("%s was signalled: %v", label, err)
				}
			}
			wrong := cmd
			wrong.Endpoint = otherAttachment.Endpoint
			wrong.Endpoint.HostID = "impostor"
			if _, err := a.SubmitInbox(ctx, wrong); err == nil {
				t.Fatal("impostor endpoint accepted")
			}
			assertLive(running, "original after endpoint refusal")

			plainReplay := cmd
			plainReplay.ItemID, plainReplay.Mode = retainedID, "accumulate"
			var typed seam.TypedError
			if _, err := a.SubmitInbox(ctx, plainReplay); !errors.As(err, &typed) || typed.UnderlyingCause.Type != "inbox_item_identity_conflict" {
				t.Fatalf("ordinary replay of a retained item was eligible for delivery: %v", err)
			}
			assertLive(running, "original after ordinary replay refusal")

			sibling := seam.InboxSubmit{AttachmentCoordinate: otherAttachment, ExactTarget: true, ItemID: seam.NewOpaqueID(),
				Content: seam.TextContent("sibling queue writer"), Mode: "accumulate"}
			entered, release := make(chan struct{}), make(chan struct{})
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			held := holdSiblingInboxSync(t, s, other.ConversationID, entered, release)
			defer held()
			defer unblock()
			siblingDone := make(chan error, 1)
			go func() {
				_, err := s.SubmitInbox(ctx, sibling)
				siblingDone <- err
			}()
			select {
			case <-entered:
			case err := <-siblingDone:
				t.Fatalf("sibling writer returned before reaching fsync: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("sibling writer did not reach fsync")
			}

			writer, err := s.homes.ConversationLifecycle().Acquire(ctx, string(from.ConversationID))
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Release()
			retained := cmd
			retained.ItemID = retainedID
			if _, err := a.SubmitInbox(ctx, retained); !errors.As(err, &typed) || typed.UnderlyingCause.Type != "inbox_item_identity_conflict" {
				t.Fatalf("saved identity from an earlier host was eligible to signal: %v", err)
			}
			assertLive(running, "original after retained identity refusal")
			submitCtx, cancelSubmit := context.WithCancel(ctx)
			defer cancelSubmit()
			type submission struct {
				item seam.InboxItem
				err  error
			}
			done := make(chan submission, 1)
			start := time.Now()
			go func() {
				item, err := a.SubmitInbox(submitCtx, cmd)
				done <- submission{item, err}
			}()
			select {
			case <-running.ctx.Done():
				t.Logf("exact operation %s received cancellation before lifecycle writer release after %s", original, time.Since(start))
			case result := <-done:
				t.Fatalf("submission returned without signalling: %+v", result)
			case <-time.After(time.Second):
				t.Fatal("live target still running with lifecycle writer held")
			}
			t.Logf("exact cancellation also preceded sibling inbox AppendFact/fsync release")
			readDone := make(chan error, 1)
			go func() {
				_, err := s.ListInbox(ctx, otherAttachment)
				readDone <- err
			}()
			select {
			case err := <-readDone:
				if err != nil {
					t.Fatal(err)
				}
				t.Log("ordinary sibling inbox observer returned during held fsync")
			case <-time.After(time.Second):
				t.Fatal("inbox observer blocked behind sibling fsync")
			}
			unblock()
			if err := <-siblingDone; err != nil {
				t.Fatal(err)
			}
			if _, err := s.SubmitInbox(ctx, sibling); err != nil {
				t.Fatalf("ordinary same-ID replay: %v", err)
			}
			assertInboxQueueFactCount(t, s, other.ConversationID, sibling.ItemID, 1)
			assertLive(distinct, "other conversation")
			items, err := s.ListPendingInboxForConversation(ctx, from.ConversationID, "")
			if err != nil || len(items) != 1 || items[0].ItemID != cmd.ItemID || items[0].InterruptOperationID != original {
				t.Fatalf("terminal read does not see the admitted intent: %+v %v", items, err)
			}
			collision := cmd
			collision.AttachmentCoordinate = otherAttachment
			for _, mode := range []string{"interrupt", "accumulate"} {
				collision.Mode = mode
				var typed seam.TypedError
				if _, err := a.SubmitInbox(ctx, collision); !errors.As(err, &typed) || typed.UnderlyingCause.Type != "inbox_item_identity_conflict" {
					t.Fatalf("cross-conversation %s did not refuse the in-flight identity: %v", mode, err)
				}
			}
			assertLive(distinct, "other conversation after both conflicts")
			if _, err := a.SubmitInbox(ctx, cmd); !errors.As(err, &typed) || typed.Code != seam.CodeConversationBusy || typed.UnderlyingCause.Type != "inbox_item_submitting" {
				t.Fatalf("same-item retry while queueing must remain retryable: %v", err)
			}
			select {
			case result := <-done:
				t.Fatalf("queue write completed with writer still held: %+v", result)
			default:
			}
			if fail {
				cancelSubmit()
			} else {
				writer.Release()
			}
			var result submission
			select {
			case result = <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("submission did not return")
			}
			writer.Release()
			if fail {
				if !errors.Is(result.err, context.Canceled) {
					t.Fatalf("lifecycle failure did not reach caller: %+v", result)
				}
				if _, ok := s.ReadInboxItem(cmd.ItemID); ok {
					t.Fatal("failed queue was reported as saved")
				}
			} else {
				rows, err := s.ListInbox(ctx, fromAttachment)
				if result.err != nil || err != nil || len(rows) != 1 || rows[0].ItemID != cmd.ItemID ||
					rows[0].InterruptOperationID != original || rows[0].Content.Blocks[0].Text != "replacement" {
					t.Fatalf("replacement was not retained exactly once: %v %+v %+v", err, result, rows)
				}
			}
			close(running.release)
			var newer interruptWitnessTurn
			if fail {
				select {
				case <-terminal:
				case <-time.After(5 * time.Second):
					t.Fatal("original operation did not settle")
				}
				// The result frame is sent before the operation leaves the authority's in-flight set
				// (message/receipt.go, finalize), and a send to the conversation is refused as busy until it has.
				// Wait for that departure, not for the result, before the next turn is sent.
				for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
					active, err := a.IsOperationActive(ctx, original)
					if err != nil {
						t.Fatal(err)
					}
					if !active {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("original operation stayed in flight after its result")
					}
				}
				current, err := readCoordinate(ctx, from.ConversationID)
				if err != nil {
					t.Fatal(err)
				}
				_, newer, _ = startTurn(current, fromAttachment)
			} else {
				newer = awaitTurn(from.ConversationID)
			}
			replay, err := a.SubmitInbox(ctx, cmd)
			if err != nil || replay.ItemID != cmd.ItemID || replay.InterruptOperationID != original {
				t.Fatalf("retry lost original binding: %+v %v", replay, err)
			}
			assertLive(newer, "new operation after retry")
			assertLive(distinct, "other conversation after retry")
			t.Logf("same-item retry retained target %s; newer and distinct contexts remained live", original)
		})
	}
}

// heldTranscriptSync is the hold holdSiblingInboxSync puts on one transcript's sync. transcriptFileSync is read by
// every transcript write, and a test's message authority keeps writing after the test body returns: a turn that is
// still finishing records its delivery, and only the authority's Close, in a cleanup, waits for it. A hold that swapped
// the package-global back in a deferred restore raced that write (go test -race: write in the restore, read in
// writeTranscriptBytes from a dispatch goroutine). So the global is wrapped once, here, and a hold is put on and taken
// off with an atomic store: a write that lands after the hold is taken off simply syncs.
var (
	heldTranscriptSync  atomic.Pointer[func(*os.File) error]
	plainTranscriptSync = transcriptFileSync
)

func init() {
	transcriptFileSync = func(file *os.File) error {
		if hold := heldTranscriptSync.Load(); hold != nil {
			return (*hold)(file)
		}
		return plainTranscriptSync(file)
	}
}

// holdSiblingInboxSync holds the first sync of id's transcript until release closes and returns the function that
// takes the hold off. One hold at a time.
func holdSiblingInboxSync(t *testing.T, s *Store, id seam.OpaqueID, entered chan<- struct{}, release <-chan struct{}) func() {
	t.Helper()
	path, _, err := s.transcriptFiles.path(string(id))
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	hold := func(file *os.File) error {
		if file.Name() == path {
			once.Do(func() {
				close(entered)
				<-release
			})
		}
		return plainTranscriptSync(file)
	}
	if !heldTranscriptSync.CompareAndSwap(nil, &hold) {
		t.Fatal("a transcript sync is already held")
	}
	return func() { heldTranscriptSync.CompareAndSwap(&hold, nil) }
}
