package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const goalWakeFactName = "goal_wake_recovery_v1"

// GoalWakeRecovery is an observation, never permission to replay a claim.
// Missing evidence includes legacy records and must be treated as uncertain.
type GoalWakeRecovery struct {
	State     string
	Wake      seam.WakeAdmission
	Published bool
}

type goalWakeFact struct {
	Phase     string                  `json:"phase"`
	GoalID    seam.OpaqueID           `json:"goal_id,omitempty"`
	CommandID seam.OpaqueID           `json:"command_id,omitempty"`
	ItemID    seam.OpaqueID           `json:"item_id"`
	ClaimID   seam.OpaqueID           `json:"claim_id,omitempty"`
	Operation seam.OpaqueID           `json:"operation_id,omitempty"`
	Boundary  seam.InboxBoundary      `json:"boundary,omitempty"`
	Sequence  uint64                  `json:"sequence,omitempty"`
	Wake      *seam.WakeAdmission     `json:"wake,omitempty"`
	Command   *seam.WakeCreateCommand `json:"command,omitempty"`
}

func (s *Store) supersedeGoalWake(ctx context.Context, item seam.InboxItem) error {
	if item.Origin != "goal" {
		return nil
	}
	return s.appendGoalWakeFact(ctx, item.ConversationID, goalWakeFact{Phase: "superseded", ItemID: item.ItemID})
}

// Record the exact immutable receipt before publishing a runnable inbox item.
func (s *Store) recordGoalWakePublication(ctx context.Context, goal seam.OpaqueID, wake seam.WakeAdmission) error {
	return s.appendGoalWakeFact(ctx, wake.Destination.ConversationID, goalWakeFact{Phase: "published", GoalID: goal,
		CommandID: wake.CommandID, ItemID: wake.WorkOriginID, Wake: &wake})
}

func (s *Store) appendGoalWakeFact(ctx context.Context, conversation seam.OpaqueID, fact goalWakeFact) error {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	return files.AppendFact(ctx, string(conversation), goalWakeFactName, fact)
}

// goalWakeChain validates a contiguous committed chain and includes the exact
// predecessor and every successor, so a rehomed claim cannot be overlooked.
func goalWakeChain(target seam.GoalTarget) ([]seam.OpaqueID, error) {
	if target.ChainState == "unavailable" || target.StandingAgentID == "" || target.Original.ConversationID == "" ||
		target.Original.StandingAgentID != target.StandingAgentID || target.Current.StandingAgentID != target.StandingAgentID {
		return nil, fmt.Errorf("goal wake recovery: exact target chain unavailable")
	}
	ids := []seam.OpaqueID{target.Original.ConversationID}
	seen := map[seam.OpaqueID]bool{ids[0]: true}
	for _, link := range target.SuccessorLinks {
		if link.RolloverCommandID == "" || link.Predecessor.ConversationID != ids[len(ids)-1] ||
			link.Predecessor.StandingAgentID != target.StandingAgentID || link.Successor.StandingAgentID != target.StandingAgentID ||
			link.Successor.ConversationID == "" || seen[link.Successor.ConversationID] {
			return nil, fmt.Errorf("goal wake recovery: invalid committed successor chain")
		}
		ids = append(ids, link.Successor.ConversationID)
		seen[link.Successor.ConversationID] = true
	}
	if ids[len(ids)-1] != target.Current.ConversationID {
		return nil, fmt.Errorf("goal wake recovery: current target differs from chain")
	}
	return ids, nil
}

func (s *Store) inspectGoalWake(ctx context.Context, target seam.GoalTarget, goalID, commandID, expectedItem seam.OpaqueID) (GoalWakeRecovery, *goalWakeFact, error) {
	if goalID == "" || commandID == "" {
		return GoalWakeRecovery{}, nil, fmt.Errorf("goal wake recovery: exact goal and command required")
	}
	ids, err := goalWakeChain(target)
	if err != nil {
		return GoalWakeRecovery{}, nil, err
	}
	var prepared *goalWakeFact
	var published *seam.WakeAdmission
	var claims inboxClaimHistory
	var superseded []goalWakeFact
	for _, id := range ids {
		lines, err := s.strictInboxClaimHistory(ctx, id, goalWakeFactName)
		if err != nil {
			return GoalWakeRecovery{}, nil, err
		}
		for _, raw := range lines {
			var fact goalWakeFact
			if err = json.Unmarshal(raw, &fact); err != nil {
				return GoalWakeRecovery{}, nil, fmt.Errorf("goal wake recovery: unreadable evidence: %w", err)
			}
			if fact.Phase == "claim" || fact.Phase == "claim_aborted" {
				claims.observe(id, fact.ItemID, fact.Operation, fact.ClaimID, fact.Boundary, fact.Sequence, fact.Phase == "claim_aborted")
				continue
			}
			if fact.Phase == "superseded" {
				superseded = append(superseded, fact)
				continue
			}
			if fact.Phase == "published" && fact.GoalID == goalID && fact.CommandID == commandID {
				// A receipt line that saved no admission is a partial append: skip
				// it and keep the newest receipt that did save one.
				if fact.Wake == nil {
					continue
				}
				copy := *fact.Wake
				published = &copy
				continue
			}
			if fact.Phase != "prepared" || fact.GoalID != goalID || fact.CommandID != commandID {
				continue
			}
			// The saved preparation is the app's own record of what it sent; the
			// newest saved copy is the one used. A line that saved no admission or
			// command cannot be replayed and is skipped.
			if fact.Wake == nil || fact.Command == nil {
				continue
			}
			copy := fact
			prepared = &copy
		}
	}
	if prepared == nil {
		return GoalWakeRecovery{State: "missing"}, nil, nil
	}
	// The saved preparation names the item and the caller's hook binds it; an
	// older expectation from the goal record does not override what was sent.
	wake := *prepared.Wake
	if published != nil {
		// A published receipt is newer than its preparation: replay that copy.
		wake = *published
	}
	if claims.claimed(prepared.ItemID) {
		return GoalWakeRecovery{State: "claimed", Wake: wake, Published: published != nil}, prepared, nil
	}
	for _, item := range superseded {
		if item.ItemID == prepared.ItemID {
			return GoalWakeRecovery{State: "settled", Wake: wake, Published: published != nil}, prepared, nil
		}
	}
	f := s.flight()
	f.mu.Lock()
	live := f.wakes[prepared.ItemID]
	f.mu.Unlock()
	if live != nil {
		return GoalWakeRecovery{State: "live", Wake: live.admission}, prepared, nil
	}
	return GoalWakeRecovery{State: "safe", Wake: wake, Published: published != nil}, prepared, nil
}

func (s *Store) InspectGoalWakeRecovery(ctx context.Context, target seam.GoalTarget, goalID, commandID, expectedItem seam.OpaqueID) (GoalWakeRecovery, error) {
	wakeHookAdmissionMu.Lock()
	defer wakeHookAdmissionMu.Unlock()
	result, _, err := s.inspectGoalWake(ctx, target, goalID, commandID, expectedItem)
	return result, err
}

// RestoreGoalWake rechecks evidence while publication and rollover are fenced.
// The caller's hook must validate the latest goal lifecycle and bind this exact item.
func (s *Store) RestoreGoalWake(ctx context.Context, target seam.GoalTarget, goalID, commandID, expectedItem seam.OpaqueID, hook WakeAdmissionCommitHook) (seam.WakeAdmission, error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	wakeHookAdmissionMu.Lock()
	defer wakeHookAdmissionMu.Unlock()
	rollover, err := s.ReadContextSuccessor(ctx, target.Current.ConversationID)
	if err != nil {
		return seam.WakeAdmission{}, err
	}
	if rollover.CommandID != "" && rollover.Phase == "committed" {
		return seam.WakeAdmission{}, generationStale("wake_successor_committed")
	}
	result, fact, err := s.inspectGoalWake(ctx, target, goalID, commandID, expectedItem)
	if err != nil {
		return seam.WakeAdmission{}, err
	}
	if result.State == "live" {
		return result.Wake, fmt.Errorf("goal wake recovery: wake is already live; inspect its delivery")
	}
	if result.State != "safe" || fact == nil || hook == nil {
		return seam.WakeAdmission{}, fmt.Errorf("goal wake recovery: %s delivery cannot be automatically replayed", result.State)
	}
	wake, cmd := result.Wake, *fact.Command
	item, err := prepareWakeInbox(wake.Producer, cmd, wake, target.Current)
	if err != nil {
		return wake, err
	}
	queueSequence, finishVisibility, err := s.reserveWakeVisibility(ctx, target.Current.ConversationID)
	if err != nil {
		return wake, err
	}
	defer finishVisibility()
	if err = hook(ctx, wake); err != nil {
		return wake, err
	}
	producer := &WorkProducer{identity: wake.Producer}
	event := seam.WorkQueuedEvent{SchemaVersion: seam.WorkQueuedSchema, WorkOriginID: wake.WorkOriginID, OperationID: wake.OperationID,
		ReceiptID: wake.ReceiptID, Producer: wake.Producer, Source: wake.Source, Destination: wake.Destination, WakeSequence: wake.WakeSequence, Input: cmd.Input}
	payload, err := json.Marshal(event)
	if err != nil {
		return wake, err
	}
	frame := seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{FrameID: wake.Frame.FrameID, ConversationID: wake.Destination.ConversationID}, OperationID: wake.OperationID,
		SchemaVersion: seam.WorkQueuedSchema, EventKey: "work.queued", Payload: payload, CreatedAt: wake.CreatedAt}
	if result.Published {
		// The original frame belonged to a prior process. Retain its immutable
		// receipt as history; do not invent a new frame at its old sequence.
		registerWorkOrigin(wake.WorkOriginID, wake.Producer, cmd.ProducerRevision, dispatchOrigin{kind: wakeActionDiscriminator,
			operationID: wake.OperationID, target: cmd.Destination, binding: cmd.Binding, routeModel: cmd.RouteModel, input: cmd.Input})
	} else {
		wake, err = s.publishWakeFrame(context.WithoutCancel(ctx), producer, cmd, wake, frame)
		if err != nil {
			return wake, err
		}
		if err = s.recordGoalWakePublication(context.WithoutCancel(ctx), goalID, wake); err != nil {
			return wake, err
		}
	}
	f := s.flight()
	f.mu.Lock()
	replay, guardErr := wakePublicationReplay(f, wake, cmd)
	if guardErr != nil {
		f.mu.Unlock()
		s.log.Error("conversation.wake.recovery_publication_conflict", "module", "conversation", "work_origin_id", wake.WorkOriginID, "command_id", commandID,
			"cause", guardErr.Error(), "effect", "binding saved; check which operation owns the saved binding before retrying")
		return wake, guardErr
	}
	if replay {
		f.mu.Unlock()
		return wake, nil
	}
	if err = s.persistWakeInboxLocked(f, item, wake, cmd, true); err != nil {
		f.mu.Unlock()
		return wake, err
	}
	s.publishWakeInbox(ctx, f, wake.Producer, cmd, wake, item)
	f.wakes[wake.WorkOriginID] = &wakeRecord{admission: wake, command: cmd, queueSequence: queueSequence}
	queued := item.item
	f.mu.Unlock()
	if result.Published {
		s.logInboxReoffered(queued, wake.Producer.Kind)
	}
	s.log.Info("conversation.wake.recovered", "module", "conversation", "goal_id", goalID, "command_id", commandID, "work_origin_id", wake.WorkOriginID,
		"original_conversation_id", wake.Destination.ConversationID, "conversation_id", target.Current.ConversationID, "historical_frame", result.Published)
	return wake, nil
}
