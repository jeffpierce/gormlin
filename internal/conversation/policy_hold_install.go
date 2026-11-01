package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// restoredHoldCommand rebuilds the held turn's command from its admission
// line, with the origin the line recorded; only the process-local endpoint is
// this process's. The checkpoint carries the provider-facing request; the
// command is what the restored worker needs to identify and journal the turn.
func restoredHoldCommand(a seam.Accepted, origin seam.AcceptedOrigin, endpoint seam.SurfaceEndpoint) (seam.SendCommand, error) {
	if a.Input == nil {
		return seam.SendCommand{}, fmt.Errorf("conversation: admission of operation %s retains no input", a.OperationID)
	}
	items := make([]seam.OpaqueID, 0, len(a.InboxItems))
	for _, item := range a.InboxItems {
		items = append(items, item.ItemID)
	}
	origin.Endpoint = endpoint
	env := a.Envelope
	env.SchemaVersion, env.Delivery = seam.SchemaSendCommand, nil
	return seam.SendCommand{Envelope: env, InboxItems: items, InboxBatch: a.InboxItems,
		Origin:    &origin,
		CommandID: a.CommandID, StandingAgentID: a.StandingAgentID, ConversationID: a.ConversationID,
		ConversationHeadID: a.ConversationHeadID, ExpectedConversationGeneration: a.ExpectedConversationGeneration,
		MessageID: a.MessageID, MessageGeneration: a.MessageGeneration, ModelBindingID: a.SelectedBinding.ModelBindingID,
		ExecutionMode: a.SelectedBinding.ExecutionMode, Input: *a.Input, Stream: true}, nil
}

// installHold registers a hold taken before any provider request again, with
// the dispatch reservation its turn held. Its rulings come back as recorded; a
// raise whose settings edit the stop interrupted fails, leaving the hold open
// for another ruling. The restored worker is started by the park host, which
// finds this hold active; approving it dispatches the turn from its admission.
func (s *Store) installHold(ctx context.Context, files *TranscriptFiles, conversationID string, h *foldedHold,
	adm AdmissionLine, overrides []seam.PolicyRuleOverride) error {
	policyHolds.mu.Lock()
	_, present := policyHolds.holds[h.id]
	policyHolds.mu.Unlock()
	if present {
		return nil
	}
	endpoint := *s.currentEndpoint
	var accepted seam.Accepted
	if err := json.Unmarshal(adm.Accepted, &accepted); err != nil {
		return fmt.Errorf("conversation: decode admission of held operation %s: %w", h.op, err)
	}
	if active := h.active(); active != nil && active.Receipt.State == "pending" {
		active.Receipt.State, active.Receipt.Cause, active.Receipt.UpdatedAt = "failed", "restart_interrupted_raise", time.Now().UTC()
		if err := files.AppendFact(ctx, conversationID, factPolicyHold, policyHoldFact{Kind: holdFactRuling, ParkID: h.id,
			OperationID: h.op, At: time.Now().UTC(), Ruling: active}); err != nil {
			return err
		}
	}
	command, err := restoredHoldCommand(accepted, adm.Origin, endpoint)
	if err != nil {
		return err
	}
	if _, ok := dispatchIntentFor(string(h.op)); !ok {
		if err = admitCommandIntent(command, accepted); err != nil {
			return err
		}
		if err = s.MarkDispatchStarted(ctx, h.op); err != nil {
			return err
		}
		if _, err = appendFrame(ctx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: accepted.ConversationID},
			OperationID: h.op, SchemaVersion: seam.SchemaAccepted, EventKey: "accepted", Payload: adm.Accepted, CreatedAt: accepted.CreatedAt}); err != nil {
			return err
		}
	}
	owner := h.opened.Owner
	owner.PrincipalID, owner.Endpoint = endpoint.PrincipalID, endpoint
	state := "parked"
	if active := h.active(); active != nil && (active.Receipt.State == "ready" || active.Receipt.State == "cancel_requested") {
		state = active.Receipt.State
	}
	hold := &policyHold{id: h.id, principal: endpoint.PrincipalID, conversation: accepted.ConversationID, operation: h.op, state: state,
		reason: h.opened.Reason, revision: uint64(1 + len(h.order)), created: h.opened.Created, updated: h.lastAt,
		checkpoint: *h.opened.Checkpoint, owner: owner, usage: h.opened.Usage, command: &command, accepted: &accepted, store: s}
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	policyHolds.holds[h.id] = hold
	for _, id := range h.order {
		g := h.rulings[id]
		command := g.Command
		command.Endpoint = endpoint
		policyHolds.rulings[id] = &policyRuling{command: command, receipt: g.Receipt, owner: owner, store: s}
	}
	for _, o := range overrides {
		retainPolicyRuleOverride(h.op, o)
	}
	s.log.Info("conversation receipt", "module", "conversation", "receipt", true, "stage", "policy-hold-restored",
		"park_id", h.id, "operation_id", h.op, "conversation_id", conversationID, "state", state, "rulings", len(h.order),
		"provider_request_sent", false)
	return nil
}
