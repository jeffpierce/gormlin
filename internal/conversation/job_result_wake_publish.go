package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// jobResultChain fences publication with rollover and requires the entire
// committed chain; an ambiguous link must never be interpreted as absence.
func (s *Store) jobResultChain(ctx context.Context, original seam.ConversationCoordinate) (seam.ConversationCoordinate, []seam.OpaqueID, error) {
	current, err := readCoordinate(ctx, original.ConversationID)
	if err != nil {
		return current, nil, err
	}
	if current.StandingAgentID != original.StandingAgentID {
		return current, nil, generationStale("job_result_standing")
	}
	ids := []seam.OpaqueID{current.ConversationID}
	seen := map[seam.OpaqueID]bool{current.ConversationID: true}
	for {
		link, err := s.ReadContextSuccessor(ctx, current.ConversationID)
		if err != nil {
			return current, nil, err
		}
		if link.CommandID == "" || link.Phase != "committed" {
			return current, ids, nil
		}
		if link.Predecessor.ConversationID != current.ConversationID || link.Predecessor.StandingAgentID != original.StandingAgentID || link.Successor == nil || link.Successor.ConversationID == "" || link.Successor.StandingAgentID != original.StandingAgentID || seen[link.Successor.ConversationID] {
			return current, nil, fmt.Errorf("job result: invalid committed successor chain")
		}
		current, err = readCoordinate(ctx, link.Successor.ConversationID)
		if err != nil {
			return current, nil, err
		}
		if current.StandingAgentID != original.StandingAgentID {
			return current, nil, generationStale("job_result_successor_standing")
		}
		seen[current.ConversationID] = true
		ids = append(ids, current.ConversationID)
	}
}

func jobWakeUncertain(kind, message string) error {
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting, Retryability: seam.RetryAfterUserAction,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual, Presentation: seam.PresentationUserAction,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: kind}}
}

// publishDurableJobResult saves identity before exposure and recovers only a
// proven unclaimed exact wake.
func (s *Store) publishDurableJobResult(ctx context.Context, record seam.JobResultOutboxRecord, qualified seam.JobProducer, parent seam.JobParent, revision uint64) (seam.JobResultPublication, error) {
	input, err := jobResultInput(record.Result)
	if err != nil {
		return seam.JobResultPublication{}, err
	}
	producer, err := s.resultProducer(ctx, qualified)
	if err != nil {
		return seam.JobResultPublication{}, err
	}
	cmd := seam.WakeCreateCommand{CommandID: record.ResultID, ProducerRevision: 1, ParentWorkOriginID: parent.ParentWorkOriginID,
		Source: parent.Conversation, Binding: parent.Binding, RouteModel: parent.RouteModel, ExpectedConfigRevision: revision,
		Input: input, InboxOrigin: "job", InboxSourceRef: jobs.JobResultSourceRef(record.Result.Source.JobID)}
	out, disposition, err := s.publishDurableJobWake(ctx, producer, cmd, true, seam.ConversationCoordinate{}, nil)
	if err == nil {
		switch disposition {
		case "claimed":
			err = jobWakeUncertain("job_result_delivery_unknown", "The result wake was claimed; inspect the conversation before retrying.")
		case "withdrawn":
			err = jobWakeUncertain("job_result_withdrawn", "The result wake was withdrawn and cannot be replayed.")
		}
	}
	return out, err
}

func (s *Store) publishDurableJobWake(ctx context.Context, producer *WorkProducer, requested seam.WakeCreateCommand, followSuccessors bool, previous seam.ConversationCoordinate, qualify MergeWakeQualifier) (seam.JobResultPublication, string, error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	wakeHookAdmissionMu.Lock()
	defer wakeHookAdmissionMu.Unlock()
	var out seam.JobResultPublication
	current, chain, err := s.jobResultChain(ctx, requested.Source)
	if err != nil {
		return out, "", err
	}
	if !followSuccessors && len(chain) != 1 {
		return out, "", generationStale("merge_wake_submitter_replaced")
	}
	f := s.flight()
	f.mu.Lock()
	var inputSequence int64
	if qualify != nil {
		inputSequence = mergeWakeOperatorSequence(f, current.ConversationID)
	}
	f.mu.Unlock()
	if previous.ConversationID != "" && !slices.Contains(chain, previous.ConversationID) {
		// An explicit goal tag can transfer responsibility to a different
		// conversation. Check for any wake already owed to the former owner.
		chain = append(chain, previous.ConversationID)
	}
	prepared, published, claimed, withdrawn, err := s.jobWakeHistory(ctx, chain, requested.CommandID)
	if err != nil {
		return out, "", err
	}
	if qualify != nil && prepared != nil && prepared.Command.Source.ConversationID != requested.Source.ConversationID {
		out = *prepared.Publication
		if published != nil {
			out = *published
		}
		if withdrawn {
			return out, "withdrawn", nil
		}
		// The former owner may have begun a live claim that can still abort.
		f.mu.Lock()
		row := f.inbox[out.Wake.WorkOriginID]
		unsettled := row != nil && (row.claim != nil || row.item.State == "pending")
		f.mu.Unlock()
		if claimed && !unsettled {
			return out, "claimed", nil
		}
		return out, "", admissionConflict("merge_wake_owner_transferred", "The same hold has a pending wake owned by the previous orchestrator.")
	}
	var cmd seam.WakeCreateCommand
	var frame seam.ConversationFrame
	if prepared == nil {
		cmd = requested
		cmd.Destination = current
		cmd, err = canonicalizeWakeCommand(cmd)
		if err != nil {
			return out, "", err
		}
		out.Wake, frame, err = s.prepareWakeIdentity(ctx, producer, cmd, cmd.Source.ConversationID != cmd.Destination.ConversationID, seam.WakeAdmission{})
		if err != nil {
			return out, "", err
		}
		out.ResultID, out.ReceiptID, out.CreatedAt = requested.CommandID, seam.NewOpaqueID(), time.Now().UTC()
		fact := jobWakeFact{Phase: "prepared", ResultID: requested.CommandID, ItemID: out.Wake.WorkOriginID, Command: &cmd, Publication: &out}
		if err = s.appendJobWakeFact(ctx, cmd.Destination.ConversationID, fact); err != nil {
			return out, "", err
		}
	} else {
		cmd, out = *prepared.Command, *prepared.Publication
		sourceMatches := cmd.Source == requested.Source
		if qualify != nil {
			sourceMatches = cmd.Source.ConversationID == requested.Source.ConversationID && cmd.Source.StandingAgentID == requested.Source.StandingAgentID
		}
		if !sourceMatches || cmd.InboxSourceRef != requested.InboxSourceRef || !reflect.DeepEqual(cmd.ParentWorkOriginID, requested.ParentWorkOriginID) || (qualify == nil && (!reflect.DeepEqual(cmd.Binding, requested.Binding) || !reflect.DeepEqual(cmd.RouteModel, requested.RouteModel))) || !reflect.DeepEqual(cmd.Input, requested.Input) || out.Wake.Producer != producer.identity {
			return out, "", admissionConflict("job_result_identity_changed", "The retained result publication does not match its original job and parent.")
		}
		if published != nil {
			out = *published
		}
		event := seam.WorkQueuedEvent{SchemaVersion: seam.WorkQueuedSchema, WorkOriginID: out.Wake.WorkOriginID, OperationID: out.Wake.OperationID, ReceiptID: out.Wake.ReceiptID, Producer: out.Wake.Producer, Source: out.Wake.Source, Destination: out.Wake.Destination, WakeSequence: out.Wake.WakeSequence, Input: cmd.Input}
		payload, marshalErr := json.Marshal(event)
		if marshalErr != nil {
			return out, "", marshalErr
		}
		frame = seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{FrameID: out.Wake.Frame.FrameID, ConversationID: out.Wake.Destination.ConversationID}, OperationID: out.Wake.OperationID, SchemaVersion: seam.WorkQueuedSchema, EventKey: "work.queued", Payload: payload, CreatedAt: out.Wake.CreatedAt}
	}
	if withdrawn {
		return out, "withdrawn", nil
	}
	f.mu.Lock()
	existing, identityErr := wakePublicationReplay(f, out.Wake, cmd)
	inFlight := false
	if r := f.inbox[out.Wake.WorkOriginID]; qualify != nil && r != nil {
		inFlight = r.claim != nil || r.item.State == "pending"
	}
	f.mu.Unlock()
	if identityErr != nil {
		return out, "", identityErr
	}
	if claimed && !inFlight {
		return out, "claimed", nil
	}
	if existing {
		if qualify != nil {
			if err := s.unparkMergeWake(ctx, out.Wake.WorkOriginID, current, inputSequence, followSuccessors, qualify); err != nil {
				return out, "", err
			}
		}
		return out, "pending", nil
	}
	item, err := prepareWakeInbox(out.Wake.Producer, cmd, out.Wake, current)
	if err != nil {
		return out, "", err
	}
	queueSequence, finishVisibility, err := s.reserveWakeVisibility(ctx, current.ConversationID)
	if err != nil {
		return out, "", err
	}
	defer finishVisibility()
	if published == nil {
		out.Wake, err = s.publishWakeFrame(context.WithoutCancel(ctx), producer, cmd, out.Wake, frame)
		if err != nil {
			return out, "", err
		}
		if err = s.appendJobWakeFact(context.WithoutCancel(ctx), cmd.Destination.ConversationID, jobWakeFact{Phase: "published", ResultID: requested.CommandID, ItemID: out.Wake.WorkOriginID, Publication: &out}); err != nil {
			return out, "", err
		}
	} else {
		registerWorkOrigin(out.Wake.WorkOriginID, out.Wake.Producer, cmd.ProducerRevision, dispatchOrigin{kind: wakeActionDiscriminator, operationID: out.Wake.OperationID, target: cmd.Destination, binding: cmd.Binding, routeModel: cmd.RouteModel, input: cmd.Input})
	}
	if qualify != nil {
		if err := qualify(ctx, current); err != nil {
			return out, "", err
		}
	}
	f.mu.Lock()
	replay, guardErr := wakePublicationReplay(f, out.Wake, cmd)
	if guardErr != nil {
		f.mu.Unlock()
		return out, "", guardErr
	}
	if replay {
		f.mu.Unlock()
		return out, "pending", nil
	}
	if qualify != nil && mergeWakeOperatorSequence(f, current.ConversationID) != inputSequence {
		f.mu.Unlock()
		return out, "", generationStale("merge_wake_input_superseded")
	}
	s.publishWakeInbox(ctx, f, out.Wake.Producer, cmd, out.Wake, item)
	f.wakes[out.Wake.WorkOriginID] = &wakeRecord{admission: out.Wake, command: cmd, queueSequence: queueSequence, mergeQualifier: qualify, mergeFollowSuccessors: followSuccessors}
	f.mu.Unlock()
	if qualify != nil {
		s.log.Info("conversation.merge_wake.published", "module", "conversation", "receipt", true, "notification_id", requested.CommandID,
			"wake_origin_id", out.Wake.WorkOriginID, "conversation_id", current.ConversationID, "recovered", prepared != nil)
	} else {
		s.log.Info("conversation.job_result.published", "module", "conversation", "result_id", requested.CommandID,
			"job_id", strings.TrimPrefix(requested.InboxSourceRef, "job "), "wake_origin_id", out.Wake.WorkOriginID,
			"conversation_id", current.ConversationID, "recovered", prepared != nil)
	}
	return out, "pending", nil
}
