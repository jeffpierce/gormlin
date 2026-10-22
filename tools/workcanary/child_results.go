package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func exerciseChildResults(ctx context.Context, p *profile, producer *conversation.WorkProducer, producerID seam.WorkProducerIdentity, auth *message.Authority, parent seam.ConversationMutation, binding seam.WorkBindingIntent, coord seam.BindingCoordinate, dispatches []savedDispatch, decision *seam.WorkAdmissionDecision) (*savedChildResults, error) {
	if producer == nil || decision == nil {
		return nil, errors.New("child-result witness lacks producer or refusal decision")
	}
	children := make([]savedDispatch, 0, 2)
	for _, d := range dispatches {
		if d.Kind == "child" {
			children = append(children, d)
		}
	}
	if len(children) != 2 {
		return nil, fmt.Errorf("child-result witness needs two child outcomes, got %d", len(children))
	}
	if children[0].TerminalOutcome != seam.OutcomeCompleted || children[1].TerminalOutcome != seam.OutcomeCancelled {
		return nil, errors.New("child-result witness requires one completed and one cancelled child outcome")
	}
	out := &savedChildResults{Producer: producerID, ProducerRevision: parent.CatalogRevision, Parent: parent.Conversation, Binding: binding, ConfigRevision: p.snapshot.Revision, Captures: make([]seam.ChildResultObservation, 0, 3)}

	for _, d := range children {
		inv, err := p.store.ReadWorkInvocation(ctx, producer, d.OriginID)
		if err != nil || inv.Result == nil || inv.Result.ReceiptID == "" {
			return nil, errors.New("child-result provider outcome lacks retained terminal receipt")
		}
		source := seam.ChildResultSource{Kind: "provider_result", OperationID: inv.Accepted.OperationID, ReceiptID: inv.Result.ReceiptID}
		obs, row, err := captureChildResultOne(ctx, p, producer, parent.CatalogRevision, d.OriginID, source)
		if err != nil {
			return nil, err
		}
		out.Captures = append(out.Captures, obs)
		out.Receipt.Captures = append(out.Receipt.Captures, row)
	}
	decisionRead, err := p.store.ReadWorkAdmissionDecision(ctx, producer, decision.WorkOriginID, decision.Command.CommandID)
	if err != nil {
		return nil, err
	}
	dSource := seam.ChildResultSource{Kind: "admission_decision", OperationID: decisionRead.Observation.OperationID, ReceiptID: decisionRead.ReceiptID, DecisionCommandID: decisionRead.Command.CommandID}
	dObs, dRow, err := captureChildResultOne(ctx, p, producer, parent.CatalogRevision, decisionRead.WorkOriginID, dSource)
	if err != nil {
		return nil, err
	}
	out.Captures = append(out.Captures, dObs)
	out.Receipt.Captures = append(out.Receipt.Captures, dRow)
	dup := seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: parent.CatalogRevision, ChildWorkOriginID: dRow.OriginID, Source: dSource}
	dupObs, err := p.store.CaptureChildResult(ctx, producer, dup)
	if err != nil || dupObs.ResultID != dObs.ResultID || dupObs.ReceiptID != dObs.ReceiptID {
		return nil, errors.New("child-result same-source capture did not deduplicate")
	}
	out.Receipt.DuplicateCapture = true
	dupReplay, err := p.store.CaptureChildResult(ctx, producer, dup)
	if err != nil || dupReplay.ResultID != dObs.ResultID || dupReplay.ReceiptID != dObs.ReceiptID {
		return nil, errors.New("child-result exact capture replay changed its observation")
	}
	changed := dup
	changed.Source.ReceiptID = seam.NewOpaqueID()
	if _, err = p.store.CaptureChildResult(ctx, producer, changed); err == nil {
		return nil, errors.New("child-result changed capture command was accepted")
	} else if causeErr := requireChildRefusal(err, seam.CodeConversationActionConflict, "capture_changed"); causeErr != nil {
		return nil, causeErr
	}
	out.Receipt.ChangedCaptureRefused = true
	page, err := p.store.ReadPendingChildResults(ctx, producer, 0, 100)
	if err != nil || len(page.Results) != 3 {
		return nil, fmt.Errorf("child-result pending page before publish has %d rows", len(page.Results))
	}
	out.Receipt.PendingBefore = len(page.Results)
	beforeStale, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return nil, err
	}
	stale := seam.ChildResultPublishCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: parent.CatalogRevision, ResultID: out.Captures[0].ResultID, Parent: parent.Conversation, Binding: binding, ExpectedConfigRevision: p.snapshot.Revision}
	if _, err = p.store.PublishChildResult(ctx, producer, stale); err == nil {
		return nil, errors.New("stale parent child-result publication was accepted")
	} else if causeErr := requireChildRefusal(err, seam.CodeGenerationStale, "wake_coordinate_stale"); causeErr != nil {
		return nil, causeErr
	}
	out.Receipt.StalePublicationRefused = true
	afterStale, err := readDurableCounts(ctx, p.ledger)
	if err != nil || afterStale != beforeStale {
		return nil, errors.New("stale child-result publication changed durable counts")
	}
	current, err := p.store.LoadTranscript(ctx, parent.Conversation.ConversationID)
	if err != nil {
		return nil, err
	}
	out.CurrentParent = conversationCoordinate(current.Conversation)
	pubCmd := seam.ChildResultPublishCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: parent.CatalogRevision, ResultID: out.Captures[0].ResultID, Parent: conversationCoordinate(current.Conversation), Binding: binding, ExpectedConfigRevision: p.snapshot.Revision}
	if parent.Attachment == nil {
		return nil, errors.New("child-result witness lacks original parent attachment")
	}
	originalAttachment := &seam.AttachmentCoordinate{Endpoint: p.endpoint, AttachmentID: parent.Attachment.AttachmentID, AttachmentRevision: parent.Attachment.Revision, ConversationID: parent.Attachment.ConversationID}
	if _, err = p.store.DetachConversation(ctx, seam.DetachConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: p.endpoint}, AttachmentID: parent.Attachment.AttachmentID, ExpectedAttachmentRevision: parent.Attachment.Revision}); err != nil {
		return nil, err
	}
	detachedCmd := pubCmd
	detachedCmd.CommandID = seam.NewOpaqueID()
	detachedCmd.OriginalAttachment = originalAttachment
	if _, err = p.store.PublishChildResult(ctx, producer, detachedCmd); err == nil {
		return nil, errors.New("detached original attachment retargeted child-result publication")
	} else if causeErr := requireChildRefusal(err, seam.CodeAttachmentStale, "attachment_mismatch"); causeErr != nil {
		return nil, causeErr
	}
	out.Receipt.DetachRetargetRefused = true
	resumed, err := p.store.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: p.endpoint}, ConversationID: current.Conversation.ConversationID})
	if err != nil || resumed.Attachment == nil {
		return nil, errors.New("child-result witness could not reopen a current attachment")
	}
	out.Receipt.AttachmentReopened = true
	freshAttachment := &seam.AttachmentCoordinate{Endpoint: p.endpoint, AttachmentID: resumed.Attachment.AttachmentID, AttachmentRevision: resumed.Attachment.Revision, ConversationID: resumed.Attachment.ConversationID}
	pubCmd.OriginalAttachment = freshAttachment
	trigger := "CREATE TRIGGER workcanary_child_result_rollback BEFORE INSERT ON child_result_deliveries BEGIN SELECT RAISE(ABORT,'workcanary child result rollback'); END"
	if err = triggerSQL(ctx, p, trigger); err != nil {
		return nil, err
	}
	beforeFault, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return nil, err
	}
	_, faultErr := p.store.PublishChildResult(ctx, producer, pubCmd)
	dropErr := triggerSQL(ctx, p, "DROP TRIGGER workcanary_child_result_rollback")
	if faultErr == nil {
		return nil, errors.New("fault-injected child-result publication committed")
	}
	if err = requireCauseText(faultErr, "workcanary child result rollback"); err != nil {
		return nil, err
	}
	if dropErr != nil {
		return nil, dropErr
	}
	out.Receipt.FaultPublicationRefused = true
	afterFaultCounts, err := readDurableCounts(ctx, p.ledger)
	if err != nil || afterFaultCounts != beforeFault {
		return nil, errors.New("faulted child-result publication changed durable counts")
	}
	afterFault, err := p.store.ReadPendingChildResults(ctx, producer, 0, 100)
	if err != nil || len(afterFault.Results) != 3 {
		return nil, errors.New("faulted publication changed pending child-result captures")
	}
	out.Receipt.PendingAfterFault = len(afterFault.Results)
	pub, err := p.store.PublishChildResult(ctx, producer, pubCmd)
	if err != nil {
		return nil, err
	}
	replay, err := p.store.PublishChildResult(ctx, producer, pubCmd)
	if err != nil || replay.ReceiptID != pub.ReceiptID || replay.ResultFrame != pub.ResultFrame {
		return nil, errors.New("child-result publication replay changed its receipt")
	}
	changedPub := pubCmd
	changedPub.ExpectedConfigRevision++
	if _, err = p.store.PublishChildResult(ctx, producer, changedPub); err == nil {
		return nil, errors.New("changed child-result publication replay was accepted")
	} else if causeErr := requireChildRefusal(err, seam.CodeConversationActionConflict, "child_publication_changed"); causeErr != nil {
		return nil, causeErr
	}
	differentPub := pubCmd
	differentPub.CommandID = seam.NewOpaqueID()
	if _, err = p.store.PublishChildResult(ctx, producer, differentPub); err == nil {
		return nil, errors.New("different child-result publication command was accepted for a published result")
	} else if causeErr := requireChildRefusal(err, seam.CodeConversationActionConflict, "child_result_already_published"); causeErr != nil {
		return nil, causeErr
	}
	out.Receipt.Published, out.Receipt.PublicationReceiptID, out.Receipt.ResultFrameID, out.Receipt.WakeOriginID = true, pub.ReceiptID, pub.ResultFrame.FrameID, pub.Wake.WorkOriginID
	after, err := p.store.ReadPendingChildResults(ctx, producer, 0, 100)
	if err != nil {
		return nil, err
	}
	if len(after.Results) != 2 {
		return nil, fmt.Errorf("published child-result page has %d pending results, expected 2", len(after.Results))
	}
	out.Receipt.PendingAfterPublish = len(after.Results)
	readback, err := p.store.ReadChildResultPublication(ctx, producer, pub.ResultID)
	if err != nil || readback.ReceiptID != pub.ReceiptID {
		return nil, errors.New("child-result publication readback changed receipt")
	}
	frames, err := p.store.ReadFrames(ctx, *freshAttachment, 0, 100)
	if err != nil {
		return nil, err
	}
	var resultFrameSequence int64
	for _, frame := range frames.Frames {
		if frame.FrameID == pub.ResultFrame.FrameID {
			resultFrameSequence = frame.ConversationSequence
		}
	}
	if resultFrameSequence <= 0 {
		return nil, errors.New("child-result publication frame was not delivered to reopened attachment")
	}
	if err = p.store.AcknowledgeFrames(ctx, *freshAttachment, resultFrameSequence); err != nil {
		return nil, err
	}
	pendingWake, err := p.store.ReadPendingWakes(ctx, current.Conversation.StandingAgentID, current.Conversation.ConversationID, 0, 25)
	if err != nil || len(pendingWake.Wakes) != 1 {
		return nil, errors.New("frame acknowledgement consumed or lost the child-result wake")
	}
	inputJSON, err := json.Marshal(pendingWake.Wakes[0].Input)
	if err != nil || !strings.Contains(string(inputJSON), "WORKCANARY_SHORT_9A") {
		return nil, errors.New("pending parent wake lacks the sourced completed-child marker")
	}
	if err := finalizeChildResultParent(ctx, p, current, parent, freshAttachment, pubCmd, pub, out); err != nil {
		return nil, err
	}
	beforeParent, err := p.store.LoadTranscript(ctx, current.Conversation.ConversationID)
	if err != nil || beforeParent.Conversation != current.Conversation || len(beforeParent.Entries) != 1 {
		return nil, errors.New("child-result publication changed the parent before wake dispatch")
	}
	if auth == nil {
		return nil, errors.New("child-result witness lacks live message authority")
	}
	wakeCmd := seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: pub.Wake.WorkOriginID, ProducerRevision: pub.Wake.ProducerRevision, Target: pub.Wake.Destination, ExpectedConfigRevision: pub.Wake.ConfigRevision, Stream: false}
	wakeAdmission, err := p.store.NewWorkDispatch(producer, p.endpoint, wakeCmd)
	if err != nil {
		return nil, err
	}
	wakeResult, err := auth.SendWork(ctx, wakeAdmission, &sink{})
	if err != nil || wakeResult.Accepted.State != seam.AcceptanceAccepted {
		return nil, errors.New("child-result parent wake was not accepted")
	}
	wakeInvocation, _, err := waitInvocation(ctx, p.ledger, p.store, producer, pub.Wake.WorkOriginID, auth, false, wakeResult.Accepted.OperationID)
	if err != nil || wakeInvocation.Result == nil || wakeInvocation.Result.Outcome != seam.OutcomeCompleted {
		return nil, errors.New("child-result parent wake did not complete")
	}
	final, err := p.store.LoadTranscript(ctx, current.Conversation.ConversationID)
	if err != nil || final.Conversation.Generation != current.Conversation.Generation+1 || len(final.Entries) != 2 {
		return nil, errors.New("child-result parent wake did not advance exactly one conversation turn")
	}
	if err := verifyChildResultSuccessor(ctx, p, out.Successor); err != nil {
		return nil, err
	}
	out.Receipt.ParentTurnCompleted, out.Receipt.ParentTurnOperationID, out.Receipt.ParentTurnOriginID = true, wakeInvocation.Accepted.OperationID, pub.Wake.WorkOriginID
	out.ParentAfter = conversationCoordinate(final.Conversation)
	out.FinalCounts, err = readDurableCounts(ctx, p.ledger)
	if err != nil {
		return nil, err
	}
	_ = coord
	return out, nil
}
