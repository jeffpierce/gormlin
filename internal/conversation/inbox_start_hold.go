package conversation

import (
	"context"
	"encoding/json"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A hold owns one complete ordered batch in process. It is not an admission,
// transcript fact, or evidence of provider effect.
type inboxStartHold struct {
	store                            *Store
	conversation, command, operation seam.OpaqueID
	principal                        seam.OpaqueID
	items                            []seam.OpaqueID
	snapshots                        [][]byte
	send                             seam.SendCommand
	sendJSON                         string
	entered                          bool
	possible                         bool
	uncertain                        bool
	recoveryUnavailable              bool
	transferred                      bool
}

type inboxStartHoldKey struct{}

const maxInboxStartHolds = 64

func inboxStartFromContext(ctx context.Context) *inboxStartHold {
	hold, _ := ctx.Value(inboxStartHoldKey{}).(*inboxStartHold)
	return hold
}

func inboxStartPending() error {
	return journalError(seam.CodeConversationBusy, "inbox_start_unresolved", "The queued batch is being checked before it can be sent or changed.")
}

// ReserveInboxStart verifies and freezes the complete snapshot before route or
// provider selection. The lifecycle lease orders the final snapshot with
// archive/delete and rollover; no external call is made under flight.mu.
func (s *Store) ReserveInboxStart(ctx context.Context, cmd seam.SendCommand) (context.Context, seam.InboxStartHold, error) {
	if s == nil || s.homes == nil || cmd.Origin == nil || cmd.Origin.Kind != "local-gui" || cmd.Origin.Endpoint.PrincipalID == "" ||
		cmd.CommandID == "" || cmd.MessageID == "" || cmd.ConversationID == "" || len(cmd.InboxItems) == 0 {
		return ctx, nil, admissionProtocol("inbox_start_identity", "The pending message batch cannot be qualified.")
	}
	frozen, identity, err := freezeWorkSend(cmd)
	if err != nil {
		return ctx, nil, err
	}
	notifyCtx, flush := stateNotificationScope(ctx)
	defer flush()
	lease, err := s.homes.ConversationLifecycle().Acquire(ctx, string(cmd.ConversationID))
	if err != nil {
		return ctx, nil, err
	}
	defer lease.Release()
	if cmd.Origin.ConversationID != cmd.ConversationID {
		return ctx, nil, admissionProtocol("inbox_start_identity", "The pending message belongs to a different conversation.")
	}
	if err := validateChoiceAttachment(ctx, cmd.Origin.AttachmentID, cmd.Origin.AttachmentRevision, cmd.Origin.Endpoint, cmd.ConversationID); err != nil {
		return ctx, nil, err
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rolloverFences[cmd.ConversationID] != "" || f.inboxStartHolds[cmd.ConversationID] != nil || len(f.inboxStartHolds) >= maxInboxStartHolds {
		return ctx, nil, inboxStartPending()
	}
	if err := f.checkInboxRehome(cmd.ConversationID); err != nil {
		return ctx, nil, err
	}
	rows := f.pendingOrdered(cmd.ConversationID, false)
	items := itemsOf(rows)
	if err := validatePendingInboxSnapshot(items, cmd.InboxItems, cmd.InboxBatch); err != nil {
		return ctx, nil, err
	}
	if !reflect.DeepEqual(seam.InboxContent(items), cmd.Input) {
		return ctx, nil, journalError(seam.CodeGenerationStale, "inbox_input_changed", "The pending messages changed before delivery.")
	}
	hold := &inboxStartHold{store: s, conversation: cmd.ConversationID, command: cmd.CommandID, principal: cmd.Origin.Endpoint.PrincipalID,
		items: append([]seam.OpaqueID(nil), cmd.InboxItems...), send: frozen, sendJSON: identity}
	for i, r := range rows {
		if r.claim != nil || r.rehome != nil || r.start != nil || r.item.Send == nil || cmd.InboxBatch[i].Send == nil {
			return ctx, nil, inboxStartPending()
		}
		_, original, e := freezeWorkSend(*r.item.Send)
		if e != nil {
			return ctx, nil, e
		}
		_, supplied, e := freezeWorkSend(*cmd.InboxBatch[i].Send)
		if e != nil || original != supplied {
			return ctx, nil, inboxStartPending()
		}
		raw, e := json.Marshal(snapshotInboxRecord(r))
		if e != nil {
			return ctx, nil, e
		}
		hold.snapshots = append(hold.snapshots, raw)
	}
	if f.inboxStartHolds == nil {
		f.inboxStartHolds = make(map[seam.OpaqueID]*inboxStartHold)
	}
	f.inboxStartHolds[cmd.ConversationID] = hold
	for _, r := range rows {
		r.start = hold
	}
	notifyStateContext(notifyCtx, seam.StateTopicConversationInbox, string(cmd.ConversationID), 0)
	return context.WithValue(ctx, inboxStartHoldKey{}, hold), hold, nil
}

// ownInboxStartLocked returns the hold only to the original in-process
// capability. Caller holds flight.mu; no callback or I/O is performed.
func ownInboxStartLocked(ctx context.Context, f *flightMemory, conversation seam.OpaqueID) *inboxStartHold {
	hold := inboxStartFromContext(ctx)
	if hold == nil || f.inboxStartHolds[conversation] != hold || hold.conversation != conversation {
		return nil
	}
	return hold
}

func inboxStartRows(f *flightMemory, rows []*inboxRecord, hold *inboxStartHold) []seam.InboxItem {
	out := make([]seam.InboxItem, 0, len(rows))
	for _, r := range rows {
		if hold != nil && r.start == hold {
			out = append(out, r.item)
		} else {
			out = append(out, visibleInboxItem(r))
		}
	}
	return out
}

func (h *inboxStartHold) BindOperation(operation seam.OpaqueID) error {
	if h == nil || h.store == nil || operation == "" {
		return inboxStartPending()
	}
	f := h.store.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.inboxStartHolds[h.conversation] != h || (h.operation != "" && h.operation != operation) {
		return inboxStartPending()
	}
	h.operation = operation
	return nil
}

func (h *inboxStartHold) MarkPossibleEffect(operation seam.OpaqueID) error {
	if h == nil || h.store == nil || operation == "" {
		return inboxStartPending()
	}
	f := h.store.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.inboxStartHolds[h.conversation] != h || h.operation != operation {
		return inboxStartPending()
	}
	h.possible = true
	return nil
}

// markInboxStartEntered only records the already-observed journal ownership;
// it creates no admission fact and runs without callbacks or I/O.
func markInboxStartEntered(ctx context.Context, conversation, operation seam.OpaqueID) error {
	hold := inboxStartFromContext(ctx)
	if hold == nil {
		return nil
	}
	f := hold.store.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.inboxStartHolds[conversation] != hold || hold.conversation != conversation || hold.operation != operation {
		return inboxStartPending()
	}
	hold.entered = true
	return nil
}

func (h *inboxStartHold) MarkUncertain(operation seam.OpaqueID) error {
	if h == nil || h.store == nil {
		return inboxStartPending()
	}
	ctx, flush := stateNotificationScope(context.Background())
	defer flush()
	f := h.store.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.inboxStartHolds[h.conversation] != h || h.operation != operation || operation == "" {
		return inboxStartPending()
	}
	if h.uncertain && !h.recoveryUnavailable {
		return nil
	}
	h.uncertain = true
	h.recoveryUnavailable = false
	notifyStateContext(ctx, seam.StateTopicConversationInbox, string(h.conversation), 0)
	return nil
}

// MarkRecoveryUnavailable exposes a missing original owner without treating
// the unconfirmed admission as failed or changing its identity.
func (h *inboxStartHold) MarkRecoveryUnavailable(operation seam.OpaqueID) error {
	if h == nil || h.store == nil || operation == "" {
		return inboxStartPending()
	}
	ctx, flush := stateNotificationScope(context.Background())
	defer flush()
	f := h.store.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.inboxStartHolds[h.conversation] != h || h.operation != operation {
		return inboxStartPending()
	}
	if h.uncertain && h.recoveryUnavailable {
		return nil
	}
	h.uncertain, h.recoveryUnavailable = true, true
	notifyStateContext(ctx, seam.StateTopicConversationInbox, string(h.conversation), 0)
	return nil
}

func (h *inboxStartHold) ReleaseBeforeEffect() error {
	return h.release(false, "")
}

func (h *inboxStartHold) TransferAccepted(operation seam.OpaqueID) error {
	return h.release(true, operation)
}

func (h *inboxStartHold) release(accepted bool, operation seam.OpaqueID) error {
	if h == nil || h.store == nil {
		return inboxStartPending()
	}
	ctx, flush := stateNotificationScope(context.Background())
	defer flush()
	f := h.store.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	// The message owner may be interrupted after the hold is transferred but
	// before it records that step. The same capability and operation can
	// acknowledge the completed transfer again without reopening the batch.
	if accepted && h.transferred && operation != "" && h.operation == operation {
		return nil
	}
	if f.inboxStartHolds[h.conversation] != h {
		return inboxStartPending()
	}
	if accepted {
		if operation == "" || h.operation != operation || !h.entered {
			return inboxStartPending()
		}
	} else if h.entered || h.possible || h.uncertain {
		return inboxStartPending()
	}
	for _, id := range h.items {
		r := f.inbox[id]
		if r == nil || r.start != h {
			return inboxStartPending()
		}
		if accepted && (r.item.State != seam.InboxStatePreparing || r.item.OperationID != operation || r.claim != nil) {
			return inboxStartPending()
		}
		if !accepted && (r.item.State != seam.InboxStatePending || r.claim != nil) {
			return inboxStartPending()
		}
	}
	for _, id := range h.items {
		f.inbox[id].start = nil
	}
	if accepted {
		h.transferred = true
	}
	delete(f.inboxStartHolds, h.conversation)
	notifyStateContext(ctx, seam.StateTopicConversationInbox, string(h.conversation), 0)
	return nil
}
