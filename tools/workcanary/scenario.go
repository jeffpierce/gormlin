package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
	"path/filepath"
	"strings"
)

func create(ctx context.Context, f flags, r receipt) (out receipt, runErr error) {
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
	r.Binding = string(coord.ModelBindingID)
	r.RouteGeneration = coord.RouteGeneration
	rawRoute, err := p.store.EnsureStandingRoute(ctx)
	if err != nil {
		return r, err
	}
	parent, err := p.store.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: p.endpoint}, StandingRouteID: rawRoute.RouteID, ExpectedRouteRevision: rawRoute.Revision, Title: "workcanary parent"})
	if err != nil {
		return r, err
	}
	producerID := seam.WorkProducerIdentity{Kind: "conversation.new.receipt", ResourceID: parent.ReceiptID, PrincipalID: p.endpoint.PrincipalID, StandingAgentID: parent.Conversation.StandingAgentID, ConversationID: parent.Conversation.ConversationID}
	producer, err := producerFor(ctx, p, producerID, parent.CatalogRevision)
	if err != nil {
		return r, err
	}
	if !f.childResults {
		if err := detachParentAttachment(ctx, p, parent); err != nil {
			return r, err
		}
	}
	auth, err := newMessageAuthority(p, intent, coord, true)
	if err != nil {
		return r, err
	}
	defer auth.Close()
	dispatches := make([]savedDispatch, 0, 3)
	type pendingWork struct {
		kind     string
		origin   seam.OpaqueID
		receipt  seam.OpaqueID
		accepted seam.WorkSendResult
		command  seam.WorkDispatchCommand
	}
	pending := make([]pendingWork, 0, 2)
	var queuedCancelOutcome seam.CancelOutcome
	var queuedReceipt *homeWaitReceipt
	var activeSibling seam.OpaqueID
	var rollbackDecision *seam.WorkAdmissionDecision
	collect := func(i int) error {
		work := pending[i]
		var inv seam.WorkInvocation
		var cancelOutcome seam.CancelOutcome
		if i == 1 && f.cancelQueued {
			inv, _, err = waitInvocation(ctx, p.ledger, p.store, producer, work.origin, auth, false, work.accepted.Accepted.OperationID)
			cancelOutcome = queuedCancelOutcome
		} else {
			inv, cancelOutcome, err = waitInvocation(ctx, p.ledger, p.store, producer, work.origin, auth, i == 1, work.accepted.Accepted.OperationID)
		}
		if err != nil {
			return err
		}
		if i == 0 {
			if inv.Result == nil || inv.Result.Outcome != seam.OutcomeCompleted {
				return terminalFailure("first sibling did not complete", inv)
			}
			marker := "WORKCANARY_SHORT_9A"
			if !responseContains(inv, marker) {
				return errors.New("first child response marker missing")
			}
			r.Origin, r.Operation, r.Receipt = string(work.origin), string(work.accepted.Accepted.OperationID), string(work.accepted.Accepted.ReceiptID)
		} else {
			if inv.Result == nil || (f.cancelQueued && inv.Result.Outcome != seam.OutcomeCancelled) || (!f.cancelQueued && inv.Result.Outcome != seam.OutcomeCancelled && inv.Result.Outcome != seam.OutcomeCompleted) {
				return terminalFailure("second sibling failed before cancellation proof", inv)
			}
			if cancelOutcome == "" {
				return errors.New("second sibling has no cancellation or completion race outcome")
			}
			r.Cancellation = string(cancelOutcome)
		}
		saved := savedDispatch{Kind: work.kind, OriginID: work.origin, AdmissionReceipt: work.receipt, OperationID: inv.Accepted.OperationID, AcceptanceReceipt: work.accepted.Accepted.ReceiptID, TerminalState: inv.State, Command: work.command}
		if inv.Result != nil {
			saved.TerminalOutcome = inv.Result.Outcome
		}
		if i == 1 && f.cancelQueued {
			saved.QueuedCancellation = true
			saved.QueueObservation = queuedReceipt
			saved.ActiveSiblingAtCancel = activeSibling
		}
		if err := enrichDispatch(ctx, p, &saved, inv); err != nil {
			return err
		}
		dispatches = append(dispatches, saved)
		r.Dispatches = dispatches
		if err := assertReplay(ctx, p, auth, producer, work.command); err != nil {
			return err
		}
		return nil
	}
	prompts := []string{"Print the integers from 1 through 600, one per line, without skipping any. Finish with WORKCANARY_SHORT_9A. Do not use tools, commands, or files.", "Enumerate the integers from 1 through 12000 in one response; do not use tools or commands."}
	if f.serial {
		prompts[0] = "Return exactly WORKCANARY_SHORT_9A. Do not use tools, commands, or files."
	}
	for i, text := range prompts {
		if i == 1 && f.cancelQueued {
			if len(pending) != 1 {
				return r, errors.New("queued-cancel requires the first sibling to be pending")
			}
			if _, err := waitFirstNativeTurn(ctx, p.ledger, p.store, producer, pending[0].origin, pending[0].accepted.Accepted.OperationID); err != nil {
				return r, err
			}
		}
		child, err := p.store.AdmitChild(ctx, producer, seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: parent.CatalogRevision, Source: parent.Conversation, Destination: parent.Conversation, ChildStandingAgentID: parent.Conversation.StandingAgentID, Binding: intent, ExpectedConfigRevision: p.snapshot.Revision, Title: fmt.Sprintf("workcanary child %d", i+1), Input: seam.TextContent(text)})
		if err != nil {
			return r, err
		}
		cmd := seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: child.WorkOriginID, ProducerRevision: parent.CatalogRevision, Target: child.Child, ExpectedConfigRevision: p.snapshot.Revision, Stream: true}
		admission, err := p.store.NewWorkDispatch(producer, p.endpoint, cmd)
		if err != nil {
			return r, err
		}
		if i == 0 {
			decision, rollbackErr := rollbackControl(ctx, p, auth, producer, admission)
			if rollbackErr != nil {
				return r, rollbackErr
			}
			r.Rollback = true
			rollbackDecision = decision
			r.AdmissionDecision = decisionReceiptFor(decision)
			cmd.CommandID = seam.NewOpaqueID()
			admission, err = p.store.NewWorkDispatch(producer, p.endpoint, cmd)
			if err != nil {
				return r, err
			}
		}
		result, err := auth.SendWork(ctx, admission, &sink{})
		if err != nil {
			return r, err
		}
		if result.Accepted.State != seam.AcceptanceAccepted {
			return r, fmt.Errorf("child work was not accepted: %s: %+v", result.Accepted.State, result.Accepted.Error)
		}
		if i == 1 {
			if f.cancelQueued {
				home := result.Accepted.ProviderSnapshot
				if home == nil || home.NativeHome.HomeID == "" {
					return r, errors.New("queued-cancel child acceptance lacks native home")
				}
				observation, err := p.homeWait.Wait(ctx, result.Accepted.OperationID, seam.OpaqueID(home.NativeHome.HomeID))
				if err != nil {
					return r, err
				}
				first, err := p.store.ReadWorkInvocation(ctx, producer, pending[0].origin)
				if err != nil {
					return r, err
				}
				if first.TerminalAt != nil {
					return r, errors.New("first native sibling was terminal before queued cancellation")
				}
				queuedReceipt = &observation
				activeSibling = first.Accepted.OperationID
				queuedCancelOutcome, err = auth.Cancel(ctx, result.Accepted.OperationID)
				if err != nil {
					return r, err
				}
			}
			if err := assertReplay(ctx, p, auth, producer, cmd); err != nil {
				return r, err
			}
		}
		pending = append(pending, pendingWork{kind: "child", origin: child.WorkOriginID, receipt: child.ReceiptID, accepted: result, command: cmd})
		if f.serial {
			if err := collect(i); err != nil {
				return r, err
			}
		}
	}
	if !f.serial {
		for _, i := range []int{1, 0} {
			if err := collect(i); err != nil {
				return r, err
			}
		}
	}
	if err := observeParentUnchanged(ctx, p, parent); err != nil {
		return r, err
	}
	wake, err := p.store.AdmitWake(ctx, producer, seam.WakeCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: parent.CatalogRevision, Source: parent.Conversation, Destination: parent.Conversation, Binding: intent, ExpectedConfigRevision: p.snapshot.Revision, Input: seam.TextContent("Return WAKE_OK."), OriginalAttachment: nil})
	if err != nil {
		return r, err
	}
	wakeCmd := seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: wake.WorkOriginID, ProducerRevision: parent.CatalogRevision, Target: wake.Destination, ExpectedConfigRevision: p.snapshot.Revision, Stream: false}
	wakeAdmission, err := p.store.NewWorkDispatch(producer, p.endpoint, wakeCmd)
	if err != nil {
		return r, err
	}
	wakeResult, err := auth.SendWork(ctx, wakeAdmission, &sink{})
	if err != nil {
		return r, err
	}
	if wakeResult.Accepted.State != seam.AcceptanceAccepted {
		return r, fmt.Errorf("wake work was not accepted: %s: %+v", wakeResult.Accepted.State, wakeResult.Accepted.Error)
	}
	wakeInvocation, _, err := waitInvocation(ctx, p.ledger, p.store, producer, wake.WorkOriginID, auth, false, wakeResult.Accepted.OperationID)
	if err != nil {
		return r, err
	}
	if wakeInvocation.Result == nil || wakeInvocation.Result.Outcome != seam.OutcomeCompleted {
		return r, terminalFailure("wake did not complete", wakeInvocation)
	}
	if !responseContains(wakeInvocation, "WAKE_OK") {
		return r, errors.New("wake response marker missing")
	}
	wakeSaved := savedDispatch{Kind: "wake", OriginID: wake.WorkOriginID, AdmissionReceipt: wake.ReceiptID, OperationID: wakeInvocation.Accepted.OperationID, AcceptanceReceipt: wakeResult.Accepted.ReceiptID, TerminalState: wakeInvocation.State, Command: wakeCmd}
	if wakeInvocation.Result != nil {
		wakeSaved.TerminalOutcome = wakeInvocation.Result.Outcome
	}
	if err := enrichDispatch(ctx, p, &wakeSaved, wakeInvocation); err != nil {
		return r, err
	}
	dispatches = append(dispatches, wakeSaved)
	r.Dispatches = dispatches
	if err := observeWakeAndParent(ctx, p, producer, parent, wake, wakeInvocation); err != nil {
		return r, err
	}
	var childState *savedChildResults
	if f.childResults {
		childState, err = exerciseChildResults(ctx, p, producer, producerID, auth, parent, intent, coord, dispatches, rollbackDecision)
		if err != nil {
			return r, err
		}
		r.ChildResultWitness = &childState.Receipt
	}
	state := savedState{Schema: stateSchema, LedgerIdentity: r.LedgerIdentity, Parent: parent, Producer: producerID, ProducerRevision: parent.CatalogRevision, Binding: intent, BindingCoordinate: coord, ConfigRevision: p.snapshot.Revision, Dispatches: dispatches, Decision: rollbackDecision, ChildResults: childState}
	if err := writeJSON(filepath.Join(f.root, stateName), state); err != nil {
		return r, err
	}
	r.Outcome = "native dispatches accepted and durably read"
	return r, nil
}

func terminalFailure(label string, inv seam.WorkInvocation) error {
	if inv.Result == nil {
		return fmt.Errorf("%s: state=%s operation=%s result absent", label, inv.State, inv.Accepted.OperationID)
	}
	return fmt.Errorf("%s: state=%s operation=%s outcome=%s error=%+v", label, inv.State, inv.Accepted.OperationID, inv.Result.Outcome, inv.Result.Error)
}

func responseContains(inv seam.WorkInvocation, marker string) bool {
	if inv.Result == nil || inv.Result.Response == nil {
		return false
	}
	var text strings.Builder
	for _, block := range inv.Result.Response.Blocks {
		if block.Type == seam.ContentBlockText {
			text.WriteString(block.Text)
		}
	}
	return strings.Contains(text.String(), marker)
}
