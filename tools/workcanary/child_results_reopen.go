package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func reopenChildResults(ctx context.Context, root string, r receipt) (out receipt, runErr error) {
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
	if err := readJSON(filepath.Join(root, stateName), &state); err != nil {
		return r, err
	}
	if state.Schema != stateSchema || state.LedgerIdentity != r.LedgerIdentity || state.ChildResults == nil {
		return r, errors.New("saved child-result state is incomplete")
	}
	child := state.ChildResults
	if !child.Receipt.MainMoved || child.Successor.ConversationID == "" || child.PublicationAttachment == nil {
		return r, errors.New("saved child-result main or attachment proof is incomplete")
	}
	attachment := *child.PublicationAttachment
	attachment.Endpoint = child.PublicationEndpoint
	child.PublicationCommand.OriginalAttachment = &attachment
	producer, err := producerFor(ctx, p, state.Producer, state.ProducerRevision)
	if err != nil {
		return r, err
	}
	before, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return r, err
	}
	if before != child.FinalCounts {
		return r, fmt.Errorf("reopen durable counts differ from create final proof: got=%+v want=%+v", before, child.FinalCounts)
	}
	for _, want := range child.Captures {
		got, err := p.store.ReadChildResult(ctx, producer, want.ResultID)
		if err != nil {
			return r, err
		}
		if got.ResultID != want.ResultID || got.ReceiptID != want.ReceiptID || got.Source != want.Source || got.ChildWorkOriginID != want.ChildWorkOriginID {
			return r, errors.New("reopen changed child-result identity")
		}
	}
	page, err := p.store.ReadPendingChildResults(ctx, producer, 0, 100)
	if err != nil || len(page.Results) != child.Receipt.PendingAfterPublish {
		return r, fmt.Errorf("reopen pending child-result count changed: got=%d", len(page.Results))
	}
	pub, err := p.store.PublishChildResult(ctx, producer, child.PublicationCommand)
	if err != nil || pub.ReceiptID != child.Publication.ReceiptID || !reflect.DeepEqual(pub.ResultFrame, child.Publication.ResultFrame) {
		return r, errors.New("reopen publication replay changed receipt")
	}
	readback, err := p.store.ReadChildResultPublication(ctx, producer, child.Publication.ResultID)
	if err != nil || readback.ReceiptID != child.Publication.ReceiptID || !reflect.DeepEqual(readback.Wake, child.Publication.Wake) {
		return r, errors.New("reopen publication readback changed identity")
	}
	changed := child.PublicationCommand
	changed.ExpectedConfigRevision++
	if _, err = p.store.PublishChildResult(ctx, producer, changed); err == nil {
		return r, errors.New("reopen changed publication replay was accepted")
	}
	inv, err := p.store.ReadWorkInvocation(ctx, producer, child.Receipt.ParentTurnOriginID)
	if err != nil || inv.Accepted.OperationID != child.Receipt.ParentTurnOperationID || inv.Result == nil || inv.Result.Outcome != seam.OutcomeCompleted {
		return r, errors.New("reopen parent-turn proof is not the saved completed invocation")
	}
	transcript, err := p.store.LoadTranscript(ctx, child.ParentAfter.ConversationID)
	if err != nil || conversationCoordinate(transcript.Conversation) != child.ParentAfter || len(transcript.Entries) != 2 {
		return r, errors.New("reopen parent head proof changed")
	}
	successor, err := p.store.LoadTranscript(ctx, child.Successor.ConversationID)
	if err != nil || conversationCoordinate(successor.Conversation) != child.Successor || len(successor.Entries) != 0 {
		return r, errors.New("reopen main successor was retargeted")
	}
	route, err := p.store.EnsureStandingRoute(ctx)
	if err != nil || route.Target.ConversationID != child.Successor.ConversationID {
		return r, errors.New("reopen Main no longer names the saved successor")
	}
	after, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return r, err
	}
	if after != before {
		return r, fmt.Errorf("reopen child-result readback changed durable counts: before=%+v after=%+v", before, after)
	}
	r.ChildResultWitness = &child.Receipt
	r.Replayed, r.Outcome = true, "replayed child-result observations and publication with no provider runtime"
	return r, nil
}
