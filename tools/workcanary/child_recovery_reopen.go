package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func reopenChildRecovery(ctx context.Context, root string, r receipt) (out receipt, runErr error) {
	f := flags{root: root, phase: "reopen"}
	p, err := openProfile(ctx, f, false)
	if err != nil {
		return r, err
	}
	defer func() {
		if e := p.close(); e != nil && runErr == nil {
			runErr = e
		}
	}()
	r.LedgerIdentity = p.ledger.Identity()
	state := savedState{}
	if err = readJSON(filepath.Join(root, stateName), &state); err != nil {
		return r, err
	}
	if state.Schema != stateSchema || state.LedgerIdentity != r.LedgerIdentity || state.ChildRecovery == nil {
		return r, errors.New("saved recovery state is incomplete")
	}
	recovery := state.ChildRecovery
	producer, err := producerFor(ctx, p, recovery.Producer, recovery.ProducerRevision)
	if err != nil {
		return r, err
	}
	coord := state.BindingCoordinate
	auth, err := newMessageAuthority(p, recovery.Binding, coord, false)
	if err != nil {
		return r, err
	}
	defer auth.Close()
	before, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return r, err
	}
	original, err := p.store.ReadChildResult(ctx, producer, recovery.OriginalCapture.ResultID)
	if err != nil {
		return r, err
	}
	if original.ResultID != recovery.OriginalCapture.ResultID || original.ReceiptID != recovery.Receipt.OriginalCaptureReceiptID || original.Source != recovery.OriginalCapture.Source || original.Outcome != seam.OutcomeFailed || original.Error == nil || original.Error.Code != seam.CodeCommitConflict || !strings.Contains(original.Error.UnderlyingCause.Message, recoveryCommitMarker) {
		return r, errors.New("reopen changed original failed capture")
	}
	recovered, err := p.store.ReadChildResult(ctx, producer, recovery.RecoveredCapture.ResultID)
	if err != nil {
		return r, err
	}
	if recovered.ResultID != recovery.RecoveredCapture.ResultID || recovered.ReceiptID != recovery.RecoveredCapture.ReceiptID || recovered.Source != recovery.RecoveredCapture.Source || recovered.Outcome != seam.OutcomeCompleted || !responseContainsContent(recovered.Response, recoveredChildMarker) {
		return r, errors.New("reopen changed recovered capture")
	}
	inv, err := p.store.ReadWorkInvocation(ctx, producer, recovery.ChildOriginID)
	if err != nil || inv.Result == nil || inv.Result.Outcome != seam.OutcomeFailed || inv.Result.ReceiptID != recovery.Receipt.OriginalProviderReceiptID || inv.State != "recovered_completed" {
		return r, errors.New("reopen lost original failed result after recovery")
	}
	replayAdopt, err := auth.AdoptRecovery(ctx, recovery.AdoptionRequest)
	if err != nil || replayAdopt.Outcome != "adopted_completed" || replayAdopt.RecoveryEventID != recovery.Receipt.RecoveryEventID || replayAdopt.RecoveryOperationID != recovery.Receipt.RecoveryOperationID || replayAdopt.ReceiptID != recovery.Receipt.AdoptionReceiptID {
		return r, errors.New("reopen adoption replay changed its receipt")
	}
	pub, err := p.store.PublishChildResult(ctx, producer, recovery.PublicationCommand)
	if err != nil || pub.ReceiptID != recovery.Receipt.PublicationReceiptID || pub.ResultFrame.FrameID != recovery.Receipt.ResultFrameID || pub.Wake.WorkOriginID != recovery.Receipt.WakeOriginID {
		return r, errors.New("reopen publication replay changed identity")
	}
	readback, err := p.store.ReadChildResultPublication(ctx, producer, recovered.ResultID)
	if err != nil || readback.ReceiptID != pub.ReceiptID || !reflect.DeepEqual(readback.Wake, pub.Wake) || !reflect.DeepEqual(readback.ResultFrame, pub.ResultFrame) {
		return r, errors.New("reopen publication readback changed frame or wake")
	}
	changed := recovery.PublicationCommand
	changed.ExpectedConfigRevision++
	if _, err = p.store.PublishChildResult(ctx, producer, changed); err == nil {
		return r, errors.New("reopen changed publication command was accepted")
	} else if e := requireChildRefusal(err, seam.CodeConversationActionConflict, "child_publication_changed"); e != nil {
		return r, e
	}
	parent, err := p.store.LoadTranscript(ctx, recovery.Parent.ConversationID)
	if err != nil {
		return r, err
	}
	if conversationCoordinate(parent.Conversation) != recovery.Parent || len(parent.Entries) != 0 {
		return r, errors.New("reopen changed parent head or transcript")
	}
	pending, err := p.store.ReadPendingWakes(ctx, recovery.Parent.StandingAgentID, recovery.Parent.ConversationID, 0, 25)
	if err != nil || len(pending.Wakes) != 1 || pending.Wakes[0].Admission.WorkOriginID != recovery.Receipt.WakeOriginID || !strings.Contains(string(mustJSON(pending.Wakes[0].Input)), recoveredChildMarker) {
		return r, errors.New("reopen changed pending recovered wake")
	}
	after, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return r, err
	}
	if after != before || after != recovery.Receipt.CountsAfter {
		return r, fmt.Errorf("reopen durable counts changed: before=%+v after=%+v saved=%+v", before, after, recovery.Receipt.CountsAfter)
	}
	r.RecoveryWitness = &recovery.Receipt
	r.CountsBefore, r.CountsAfter = &before, &after
	r.Replayed, r.Outcome = true, "replayed recovery adoption and publication with no provider runtime"
	return r, nil
}
