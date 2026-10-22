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

const recoveredChildMarker = "RECOVERED_CHILD_C6_4B"
const recoveryCommitMarker = "workcanary recovered child commit loss"

func createChildRecovery(ctx context.Context, f flags, r receipt) (out receipt, runErr error) {
	p, err := openProfile(ctx, f, true)
	if err != nil {
		return r, err
	}
	defer func() {
		if e := p.close(); e != nil && runErr == nil {
			runErr = e
		}
	}()
	r.LedgerIdentity = p.ledger.Identity()
	intent, coord, err := bindingIntent(p.snapshot)
	if err != nil {
		return r, err
	}
	r.Binding, r.RouteGeneration = string(coord.ModelBindingID), coord.RouteGeneration
	route, err := p.store.EnsureStandingRoute(ctx)
	if err != nil {
		return r, err
	}
	parent, err := p.store.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: p.endpoint}, StandingRouteID: route.RouteID, ExpectedRouteRevision: route.Revision, Title: "workcanary recovery parent"})
	if err != nil {
		return r, err
	}
	producerID := seam.WorkProducerIdentity{Kind: "conversation.new.receipt", ResourceID: parent.ReceiptID, PrincipalID: p.endpoint.PrincipalID, StandingAgentID: parent.Conversation.StandingAgentID, ConversationID: parent.Conversation.ConversationID}
	producer, err := producerFor(ctx, p, producerID, parent.CatalogRevision)
	if err != nil {
		return r, err
	}
	auth, err := newMessageAuthority(p, intent, coord, true)
	if err != nil {
		return r, err
	}
	defer auth.Close()
	child, err := p.store.AdmitChild(ctx, producer, seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: parent.CatalogRevision, Source: parent.Conversation, Destination: parent.Conversation, ChildStandingAgentID: parent.Conversation.StandingAgentID, Binding: intent, ExpectedConfigRevision: p.snapshot.Revision, Title: "recovered child", Input: seam.TextContent("Return exactly " + recoveredChildMarker + ". Do not use tools, commands, or files.")})
	if err != nil {
		return r, err
	}
	cmd := seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: child.WorkOriginID, ProducerRevision: parent.CatalogRevision, Target: child.Child, ExpectedConfigRevision: p.snapshot.Revision, Stream: false}
	admission, err := p.store.NewWorkDispatch(producer, p.endpoint, cmd)
	if err != nil {
		return r, err
	}
	state := savedState{Schema: stateSchema, LedgerIdentity: r.LedgerIdentity, Parent: parent, Producer: producerID, ProducerRevision: parent.CatalogRevision, Binding: intent, BindingCoordinate: coord, ConfigRevision: p.snapshot.Revision}
	recovery := &savedChildRecovery{Parent: parent.Conversation, Child: child.Child, ChildOriginID: child.WorkOriginID, Producer: producerID, ProducerRevision: parent.CatalogRevision, Binding: intent, ConfigRevision: p.snapshot.Revision}
	state.ChildRecovery = recovery
	triggered := false
	defer func() {
		if triggered {
			_ = triggerSQL(context.Background(), p, "DROP TRIGGER workcanary_recovered_child_commit")
		}
	}()
	if err = triggerSQL(ctx, p, "CREATE TRIGGER workcanary_recovered_child_commit BEFORE INSERT ON messages WHEN NEW.role='assistant' BEGIN SELECT RAISE(ABORT,'"+recoveryCommitMarker+"'); END"); err != nil {
		return r, err
	}
	triggered = true
	result, err := auth.SendWork(ctx, admission, &sink{})
	if err != nil {
		return r, err
	}
	if result.Accepted.State != seam.AcceptanceAccepted {
		return r, fmt.Errorf("recovery child was not accepted: %s", result.Accepted.State)
	}
	inv, _, err := waitInvocation(ctx, p.ledger, p.store, producer, child.WorkOriginID, auth, false, result.Accepted.OperationID)
	if err != nil {
		return r, err
	}
	if err = triggerSQL(ctx, p, "DROP TRIGGER workcanary_recovered_child_commit"); err != nil {
		return r, err
	}
	triggered = false
	if inv.Result == nil || inv.Result.Outcome != seam.OutcomeFailed || inv.Result.Error == nil || inv.Result.Error.Code != seam.CodeCommitConflict || !strings.Contains(inv.Result.Error.UnderlyingCause.Message, recoveryCommitMarker) {
		if inv.Result == nil || inv.Result.Error == nil {
			return r, errors.New("recovery child failed without typed ERR-COMMIT-CONFLICT")
		}
		return r, fmt.Errorf("recovery child failure code=%s cause=%s; expected %s/%s", inv.Result.Error.Code, inv.Result.Error.UnderlyingCause.Type, seam.CodeCommitConflict, recoveryCommitMarker)
	}
	if inv.Accepted.OperationID == "" || inv.Result.ReceiptID == "" {
		return r, errors.New("recovery child failure lacks operation or receipt")
	}
	if childAfter, readErr := p.store.LoadTranscript(ctx, child.Child.ConversationID); readErr != nil || conversationCoordinate(childAfter.Conversation) != child.Child || len(childAfter.Entries) != 0 {
		return r, errors.New("failed child commit changed the child head or transcript")
	}
	failureCounts, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return r, err
	}
	if failureCounts.ProviderAttempts != 1 || failureCounts.UsageAttempts != 1 || failureCounts.Invocations != 1 {
		return r, fmt.Errorf("recovery baseline provider counts=%+v; expected one provider attempt, usage attempt, and invocation", failureCounts)
	}
	recovery.Receipt.OriginalOperationID, recovery.Receipt.OriginalProviderReceiptID = inv.Accepted.OperationID, inv.Result.ReceiptID
	recovery.Receipt.CountsAfterFailure = failureCounts
	recovery.Receipt.OriginalFailureMarker = true
	state.ChildRecovery = recovery
	if err = writeJSON(filepath.Join(f.root, stateName), state); err != nil {
		return r, err
	}
	originalSource := seam.ChildResultSource{Kind: "provider_result", OperationID: inv.Accepted.OperationID, ReceiptID: inv.Result.ReceiptID}
	original, _, err := captureChildResultOne(ctx, p, producer, parent.CatalogRevision, child.WorkOriginID, originalSource)
	if err != nil {
		return r, err
	}
	recovery.OriginalCapture = original
	recovery.Receipt.OriginalResultID, recovery.Receipt.OriginalCaptureReceiptID = original.ResultID, original.ReceiptID
	state.ChildRecovery = recovery
	if err = writeJSON(filepath.Join(f.root, stateName), state); err != nil {
		return r, err
	}
	inspectReq := seam.RecoveryInspectRequest{ConversationID: child.Child.ConversationID, ExpectedHeadID: child.Child.HeadID, ExpectedGeneration: child.Child.Generation, AttemptOperationID: inv.Accepted.OperationID}
	inspect, err := auth.InspectRecovery(ctx, inspectReq)
	if err != nil {
		return r, err
	}
	if inspect.Error != nil || len(inspect.Attempts) != 1 || !inspect.Attempts[0].Qualified || inspect.Attempts[0].RemoteState != "completed" || inspect.Attempts[0].ProviderSession.ProviderSessionID == "" || inspect.Attempts[0].ProviderSession.ProviderTurnID == "" {
		return r, recoveryFailure("inspection not qualified/completed with native coordinates", inspect.Error)
	}
	recovery.Receipt.ProviderSession = inspect.Attempts[0].ProviderSession
	preview, err := auth.PreviewRecovery(ctx, inspectReq)
	if err != nil {
		return r, err
	}
	if preview.Error != nil || !preview.ProjectionComplete || preview.SnapshotID == "" || preview.Attempt.ObservationID == "" || !responseContainsContent(preview.Response, recoveredChildMarker) {
		return r, recoveryFailure("preview lacks complete marked response", preview.Error)
	}
	recovery.Receipt.PreviewSnapshotID, recovery.Receipt.PreviewObservationID = preview.SnapshotID, preview.Attempt.ObservationID
	adoptReq := seam.RecoveryAdoptRequest{RecoveryContinueRequest: seam.RecoveryContinueRequest{CommandID: seam.NewOpaqueID(), ConversationID: child.Child.ConversationID, ExpectedHeadID: child.Child.HeadID, ExpectedGeneration: child.Child.Generation, AttemptOperationID: inv.Accepted.OperationID, ObservationID: preview.Attempt.ObservationID}, SnapshotID: preview.SnapshotID}
	adopt, err := auth.AdoptRecovery(ctx, adoptReq)
	if err != nil {
		return r, err
	}
	if adopt.Error != nil || adopt.Outcome != "adopted_completed" || adopt.RecoveryEventID == "" || adopt.RecoveryOperationID == "" || adopt.ReceiptID == "" || adopt.RecoveryOperationID == inv.Accepted.OperationID || adopt.Generation != child.Child.Generation+1 {
		return r, recoveryFailure("adoption lacks distinct completed receipt", adopt.Error)
	}
	recovery.AdoptionRequest, recovery.AdoptionReply = adoptReq, adopt
	recovery.Receipt.RecoveryEventID, recovery.Receipt.RecoveryOperationID, recovery.Receipt.AdoptionReceiptID, recovery.Receipt.AdoptionCommandID = adopt.RecoveryEventID, adopt.RecoveryOperationID, adopt.ReceiptID, adopt.CommandID
	state.ChildRecovery = recovery
	if err = writeJSON(filepath.Join(f.root, stateName), state); err != nil {
		return r, err
	}
	if err = assertRecoveryProviderCounts(ctx, p, recovery.Receipt.CountsAfterFailure, "adoption"); err != nil {
		return r, err
	}
	post, err := p.store.ReadWorkInvocation(ctx, producer, child.WorkOriginID)
	if err != nil || post.Result == nil || post.Result.Outcome != seam.OutcomeFailed || post.Result.ReceiptID != recovery.Receipt.OriginalProviderReceiptID || post.State != "recovered_completed" {
		return r, fmt.Errorf("adoption lost original failed work result: state=%s expected_provider_receipt=%s read_error=%v", post.State, recovery.Receipt.OriginalProviderReceiptID, err)
	}
	originalAfter, err := p.store.ReadChildResult(ctx, producer, original.ResultID)
	if err != nil || !reflect.DeepEqual(originalAfter, original) {
		return r, errors.New("adoption changed the immutable original failed capture")
	}
	exactAdopt, err := auth.AdoptRecovery(ctx, adoptReq)
	if err != nil || exactAdopt.RecoveryEventID != adopt.RecoveryEventID || exactAdopt.RecoveryOperationID != adopt.RecoveryOperationID || exactAdopt.ReceiptID != adopt.ReceiptID {
		return r, errors.New("exact adoption replay changed its receipt")
	}
	bad := seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: parent.CatalogRevision, ChildWorkOriginID: child.WorkOriginID, Source: seam.ChildResultSource{Kind: "recovered_completion", OperationID: inv.Accepted.OperationID, ReceiptID: inv.Result.ReceiptID, RecoveryEventID: adopt.RecoveryEventID}}
	badBefore, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return r, err
	}
	if _, err = p.store.CaptureChildResult(ctx, producer, bad); err == nil {
		return r, errors.New("recovery capture accepted the original failed receipt")
	} else if e := requireChildRefusal(err, seam.CodeProtocolUnqualified, "child_result_recovery_evidence"); e != nil {
		return r, e
	}
	badAfter, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return r, err
	}
	if badAfter != badBefore {
		return r, fmt.Errorf("wrong-receipt recovery capture changed durable counts: before=%+v after=%+v", badBefore, badAfter)
	}
	recoveredSource := bad.Source
	recoveredSource.ReceiptID = adopt.ReceiptID
	recoveredCmd := bad
	recoveredCmd.CommandID, recoveredCmd.Source = seam.NewOpaqueID(), recoveredSource
	recovered, err := p.store.CaptureChildResult(ctx, producer, recoveredCmd)
	if err != nil {
		return r, err
	}
	if recovered.ResultID == original.ResultID || recovered.ReceiptID == original.ReceiptID || recovered.Outcome != seam.OutcomeCompleted || !responseContainsContent(recovered.Response, recoveredChildMarker) {
		return r, errors.New("recovered capture is not a distinct completed result")
	}
	recovery.RecoveredCapture = recovered
	recovery.Receipt.RecoveredResultID, recovery.Receipt.RecoveredReceiptID = recovered.ResultID, recovered.ReceiptID
	if err = assertRecoveryProviderCounts(ctx, p, recovery.Receipt.CountsAfterFailure, "recovered capture"); err != nil {
		return r, err
	}
	exactCapture, err := p.store.CaptureChildResult(ctx, producer, recoveredCmd)
	if err != nil || exactCapture.ResultID != recovered.ResultID || exactCapture.ReceiptID != recovered.ReceiptID {
		return r, errors.New("exact recovered capture replay changed its receipt")
	}
	alias := recoveredCmd
	alias.CommandID = seam.NewOpaqueID()
	aliasGot, err := p.store.CaptureChildResult(ctx, producer, alias)
	if err != nil || aliasGot.ResultID != recovered.ResultID || aliasGot.ReceiptID != recovered.ReceiptID {
		return r, errors.New("recovered source alias did not deduplicate")
	}
	changed := alias
	changed.Source.ReceiptID = seam.NewOpaqueID()
	if _, err = p.store.CaptureChildResult(ctx, producer, changed); err == nil {
		return r, errors.New("changed recovered capture was accepted")
	} else if e := requireChildRefusal(err, seam.CodeConversationActionConflict, "capture_changed"); e != nil {
		return r, e
	}
	if err = assertRecoveryProviderCounts(ctx, p, recovery.Receipt.CountsAfterFailure, "capture replay"); err != nil {
		return r, err
	}
	current, err := p.store.LoadTranscript(ctx, parent.Conversation.ConversationID)
	if err != nil || current.Conversation.HeadID != parent.Conversation.HeadID || current.Conversation.Generation != parent.Conversation.Generation || len(current.Entries) != 0 {
		return r, errors.New("parent changed during child recovery")
	}
	pubCmd := seam.ChildResultPublishCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: parent.CatalogRevision, ResultID: recovered.ResultID, Parent: conversationCoordinate(current.Conversation), Binding: intent, ExpectedConfigRevision: p.snapshot.Revision}
	countsBefore, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return r, err
	}
	if err = assertRecoveryProviderCounts(ctx, p, recovery.Receipt.CountsAfterFailure, "publication"); err != nil {
		return r, err
	}
	pub, err := p.store.PublishChildResult(ctx, producer, pubCmd)
	if err != nil {
		return r, err
	}
	if err = assertRecoveryProviderCounts(ctx, p, recovery.Receipt.CountsAfterFailure, "publication commit"); err != nil {
		return r, err
	}
	recovery.PublicationCommand = pubCmd
	recovery.Receipt.PublicationReceiptID, recovery.Receipt.ResultFrameID, recovery.Receipt.WakeOriginID, recovery.Receipt.WakeFrameID = pub.ReceiptID, pub.ResultFrame.FrameID, pub.Wake.WorkOriginID, pub.Wake.Frame.FrameID
	pending, err := p.store.ReadPendingWakes(ctx, current.Conversation.StandingAgentID, current.Conversation.ConversationID, 0, 25)
	if err != nil || len(pending.Wakes) != 1 {
		return r, errors.New("recovery publication did not leave exactly one pending wake")
	}
	if pending.Wakes[0].Admission.WorkOriginID != pub.Wake.WorkOriginID || !strings.Contains(string(mustJSON(pending.Wakes[0].Input)), recoveredChildMarker) {
		return r, errors.New("pending recovered wake lacks canonical marker")
	}
	parentAfter, err := p.store.LoadTranscript(ctx, parent.Conversation.ConversationID)
	if err != nil || conversationCoordinate(parentAfter.Conversation) != parent.Conversation || len(parentAfter.Entries) != 0 {
		return r, errors.New("publication changed the parent head or transcript")
	}
	recovery.Receipt.WakePending, recovery.Receipt.ParentUnchanged = true, true
	recovery.Receipt.CountsBefore = countsBefore
	recovery.Receipt.CountsAfter, err = readDurableCounts(ctx, p.ledger)
	if err != nil {
		return r, err
	}
	state.ChildRecovery = recovery
	if err = writeJSON(filepath.Join(f.root, stateName), state); err != nil {
		return r, err
	}
	r.RecoveryWitness = &recovery.Receipt
	r.Origin, r.Operation, r.Receipt, r.Outcome = string(child.WorkOriginID), string(inv.Accepted.OperationID), string(inv.Accepted.ReceiptID), "recovered child adopted and published with wake pending"
	return r, nil
}
