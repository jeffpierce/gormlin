package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func claimFixture(t *testing.T) (*Store, seam.ConversationCoordinate, []seam.InboxItem) {
	t.Helper()
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
	rehomeWake(t, s, target)
	parent := seam.JobParent{Conversation: target, Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}}
	producer := seam.JobProducer{PrincipalID: "principal", OperationID: seam.NewOpaqueID(), ConversationID: target.ConversationID, StandingAgentID: target.StandingAgentID}
	record := seam.JobResultOutboxRecord{ResultID: seam.NewOpaqueID(), Result: seam.JobTerminalResult{Source: seam.JobTarget{JobID: seam.NewOpaqueID(), JobAttemptID: seam.NewOpaqueID()}, Parent: parent}}
	if _, err := s.publishDurableJobResult(ctx, record, producer, parent, 1); err != nil {
		t.Fatal(err)
	}
	items, err := s.PrepareInboxStart(ctx, target.ConversationID)
	if err != nil || len(items) != 2 {
		t.Fatalf("pending=%+v err=%v", items, err)
	}
	return s, target, items
}

func claimCommand(target seam.ConversationCoordinate, items []seam.InboxItem) seam.SendCommand {
	ids := make([]seam.OpaqueID, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ItemID)
	}
	return seam.SendCommand{CommandID: seam.NewOpaqueID(), ConversationID: target.ConversationID, StandingAgentID: target.StandingAgentID,
		ConversationHeadID: target.HeadID, ExpectedConversationGeneration: target.Generation,
		Origin: &seam.AcceptedOrigin{Kind: "local-gui"}, InboxItems: ids, InboxBatch: items, Input: seam.InboxContent(items)}
}

func assertClaimsAborted(t *testing.T, s *Store, target seam.ConversationCoordinate, operation seam.OpaqueID, items []seam.InboxItem) {
	t.Helper()
	// The abort records are written by the background writer.
	claimSettleWG.Wait()
	for _, name := range []string{goalWakeFactName, jobResultWakeFact} {
		rows, err := s.strictInboxClaimHistory(context.Background(), target.ConversationID, name)
		if err != nil {
			t.Fatal(err)
		}
		var claimID seam.OpaqueID
		var expected inboxClaimKey
		claims, aborts := 0, 0
		for _, raw := range rows {
			if name == goalWakeFactName {
				var v goalWakeFact
				if err := json.Unmarshal(raw, &v); err != nil {
					t.Fatal(err)
				}
				if v.Operation != operation {
					continue
				}
				if v.Phase == "claim" {
					claims++
					claimID = v.ClaimID
					expected, _ = inboxClaimIdentity(v.ItemID, v.Operation, v.ClaimID, v.Boundary, v.Sequence)
				}
				key, valid := inboxClaimIdentity(v.ItemID, v.Operation, v.ClaimID, v.Boundary, v.Sequence)
				if v.Phase == "claim_aborted" && valid && key == expected {
					aborts++
				}
			} else {
				var v jobWakeFact
				if err := json.Unmarshal(raw, &v); err != nil {
					t.Fatal(err)
				}
				if v.OperationID != operation {
					continue
				}
				if v.Phase == "claimed" {
					claims++
					claimID = v.ClaimID
					expected, _ = inboxClaimIdentity(v.ItemID, v.OperationID, v.ClaimID, v.Boundary, v.Sequence)
				}
				key, valid := inboxClaimIdentity(v.ItemID, v.OperationID, v.ClaimID, v.Boundary, v.Sequence)
				if v.Phase == "claim_aborted" && valid && key == expected {
					aborts++
				}
			}
		}
		if claims != 1 || aborts != 1 || claimID == "" {
			t.Fatalf("%s: claims=%d aborts=%d claim_id=%q", name, claims, aborts, claimID)
		}
	}
	for _, item := range items {
		got, ok := s.ReadInboxItem(item.ItemID)
		if !ok || got.State != "pending" || got.OperationID != "" {
			t.Fatalf("unrestored input: %+v", got)
		}
	}
}

func TestClaimAbortOnActualToolRoundFailure(t *testing.T) {
	s, target, items := claimFixture(t)
	op := seam.NewOpaqueID()
	// Revision 1 requests turn 2 while the actual working-turn owner is empty.
	if _, err := s.PrepareInboxTurn(context.Background(), seam.LiveControlTarget{OperationID: op, Conversation: target}, 1); err == nil {
		t.Fatal("missing prior turn accepted")
	}
	assertClaimsAborted(t, s, target, op, items)
	work.mu.Lock()
	turns := len(work.turns[op])
	work.mu.Unlock()
	if turns != 0 {
		t.Fatal("failed preparation installed a working turn")
	}
}

func TestClaimAbortBeforeAdmissionMutation(t *testing.T) {
	s, target, items := claimFixture(t)
	cmd := claimCommand(target, items)
	op := seam.NewOpaqueID()
	s.configRevisionCheck = func(context.Context, uint64) error { return errors.New("synthetic config failure") }
	err := s.BeginDispatch(context.Background(), cmd, seam.Accepted{Envelope: seam.Envelope{OperationID: op, ConfigRevision: seam.ConfigRevisionInt(1)}})
	if err == nil {
		t.Fatal("failed configuration admitted dispatch")
	}
	assertClaimsAborted(t, s, target, op, items)
	if _, ok := dispatchIntentFor(string(op)); ok {
		t.Fatal("pre-admission failure installed a dispatch owner")
	}
}

func TestClaimNotAbortedAfterAdmissionMutation(t *testing.T) {
	s, target, items := claimFixture(t)
	cmd := claimCommand(target, items)
	op := seam.NewOpaqueID()
	good := s.transcriptFiles
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocked, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	s.configRevisionCheck = func(context.Context, uint64) error {
		s.transcriptFiles = &TranscriptFiles{root: blocked, open: map[string]*transcriptFileState{}}
		return nil
	}
	err := s.BeginDispatch(context.Background(), cmd, seam.Accepted{Envelope: seam.Envelope{OperationID: op, ConfigRevision: seam.ConfigRevisionInt(1)}})
	s.transcriptFiles = good
	if err == nil {
		t.Fatal("failed admission write reported success")
	}
	if intent, ok := dispatchIntentFor(string(op)); !ok || !intent.Active {
		t.Fatalf("admission owner missing: %+v", intent)
	}
	for _, item := range items {
		got, ok := s.ReadInboxItem(item.ItemID)
		if !ok || got.State != "preparing" || got.OperationID != op {
			t.Fatalf("potentially admitted item was reset: %+v", got)
		}
	}
	rows, err := s.strictInboxClaimHistory(context.Background(), target.ConversationID, goalWakeFactName)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range rows {
		var v goalWakeFact
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		if v.Operation == op && v.Phase == "claim_aborted" {
			t.Fatal("potentially admitted claim was aborted")
		}
	}
}

type cancelSecondClaim struct {
	context.Context
	mu     sync.Mutex
	checks int
	done   chan struct{}
}

func (c *cancelSecondClaim) Done() <-chan struct{} { return c.done }
func (c *cancelSecondClaim) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.checks++
	if c.checks == 2 {
		close(c.done)
	}
	if c.checks >= 2 {
		return context.Canceled
	}
	return nil
}

func TestClaimPartialMultiItemCancellation(t *testing.T) {
	s, target, items := claimFixture(t)
	cmd, op := claimCommand(target, items), seam.NewOpaqueID()
	ctx := &cancelSecondClaim{Context: context.Background(), done: make(chan struct{})}
	if err := s.claimInboxStart(ctx, cmd, op); !errors.Is(err, context.Canceled) {
		t.Fatalf("claim cancellation: %v", err)
	}
	// The abort is decided in memory before claimInboxStart returns; its
	// transcript record is written by the background writer (it logs
	// conversation.inbox.claim_record_settled when done).
	claimSettleWG.Wait()
	goalRows, err := s.strictInboxClaimHistory(context.Background(), target.ConversationID, goalWakeFactName)
	if err != nil {
		t.Fatal(err)
	}
	claims, aborts := 0, 0
	for _, raw := range goalRows {
		var v goalWakeFact
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		if v.Operation == op && v.Phase == "claim" {
			claims++
		}
		if v.Operation == op && v.Phase == "claim_aborted" {
			aborts++
		}
	}
	if claims != 1 || aborts != 1 {
		t.Fatalf("partial claims=%d aborts=%d", claims, aborts)
	}
	for _, item := range items {
		got, ok := s.ReadInboxItem(item.ItemID)
		if !ok || got.State != "pending" {
			t.Fatalf("input lost: %+v", got)
		}
	}
	if _, ok := dispatchIntentFor(string(op)); ok {
		t.Fatal("cancelled partial claim installed a dispatch")
	}
}
