package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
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
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting, Retryability: seam.RetryReconcileFirst,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: kind}}
}

// publishDurableJobResult saves identity before exposure and claims before a
// provider boundary. Recovery only requeues a proven unclaimed exact wake.
func (s *Store) publishDurableJobResult(ctx context.Context, record seam.JobResultOutboxRecord, qualified seam.JobProducer, parent seam.JobParent, revision uint64) (seam.JobResultPublication, error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	wakeHookAdmissionMu.Lock()
	defer wakeHookAdmissionMu.Unlock()
	var out seam.JobResultPublication
	current, chain, err := s.jobResultChain(ctx, parent.Conversation)
	if err != nil {
		return out, err
	}
	prepared, published, claimed, withdrawn, err := s.jobWakeHistory(ctx, chain, record.ResultID)
	if err != nil {
		return out, err
	}
	if claimed {
		return out, jobWakeUncertain("job_result_delivery_unknown", "The result wake was claimed; inspect the conversation before retrying.")
	}
	if withdrawn {
		return out, jobWakeUncertain("job_result_withdrawn", "The result wake was withdrawn and cannot be replayed.")
	}
	input, err := jobResultInput(record.Result)
	if err != nil {
		return out, err
	}
	producer, err := s.resultProducer(ctx, qualified)
	if err != nil {
		return out, err
	}
	var cmd seam.WakeCreateCommand
	var frame seam.ConversationFrame
	if prepared == nil {
		cmd = seam.WakeCreateCommand{CommandID: record.ResultID, ProducerRevision: 1, ParentWorkOriginID: parent.ParentWorkOriginID,
			Source: parent.Conversation, Destination: current, Binding: parent.Binding, RouteModel: parent.RouteModel,
			ExpectedConfigRevision: revision, Input: input, InboxOrigin: "job", InboxSourceRef: jobs.JobResultSourceRef(record.Result.Source.JobID)}
		cmd, err = canonicalizeWakeCommand(cmd)
		if err != nil {
			return out, err
		}
		out.Wake, frame, err = s.prepareWakeIdentity(ctx, producer, cmd, cmd.Source.ConversationID != cmd.Destination.ConversationID, seam.WakeAdmission{})
		if err != nil {
			return out, err
		}
		out.ResultID, out.ReceiptID, out.CreatedAt = record.ResultID, seam.NewOpaqueID(), time.Now().UTC()
		fact := jobWakeFact{Phase: "prepared", ResultID: record.ResultID, ItemID: out.Wake.WorkOriginID, Command: &cmd, Publication: &out}
		if err = s.appendJobWakeFact(ctx, cmd.Destination.ConversationID, fact); err != nil {
			return out, err
		}
	} else {
		cmd, out = *prepared.Command, *prepared.Publication
		if cmd.Source != parent.Conversation || cmd.InboxSourceRef != jobs.JobResultSourceRef(record.Result.Source.JobID) || !reflect.DeepEqual(cmd.ParentWorkOriginID, parent.ParentWorkOriginID) || !reflect.DeepEqual(cmd.Binding, parent.Binding) || !reflect.DeepEqual(cmd.RouteModel, parent.RouteModel) || !reflect.DeepEqual(cmd.Input, input) || out.Wake.Producer != producer.identity {
			return out, admissionConflict("job_result_identity_changed", "The retained result publication does not match its original job and parent.")
		}
		if published != nil {
			out = *published
		}
		event := seam.WorkQueuedEvent{SchemaVersion: seam.WorkQueuedSchema, WorkOriginID: out.Wake.WorkOriginID, OperationID: out.Wake.OperationID, ReceiptID: out.Wake.ReceiptID, Producer: out.Wake.Producer, Source: out.Wake.Source, Destination: out.Wake.Destination, WakeSequence: out.Wake.WakeSequence, Input: cmd.Input}
		payload, marshalErr := json.Marshal(event)
		if marshalErr != nil {
			return out, marshalErr
		}
		frame = seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{FrameID: out.Wake.Frame.FrameID, ConversationID: out.Wake.Destination.ConversationID}, OperationID: out.Wake.OperationID, SchemaVersion: seam.WorkQueuedSchema, EventKey: "work.queued", Payload: payload, CreatedAt: out.Wake.CreatedAt}
	}
	f := s.flight()
	f.mu.Lock()
	existing, identityErr := wakePublicationReplay(f, out.Wake, cmd)
	f.mu.Unlock()
	if identityErr != nil {
		return out, identityErr
	}
	if existing {
		return out, nil
	}
	item, err := prepareWakeInbox(out.Wake.Producer, cmd, out.Wake, current)
	if err != nil {
		return out, err
	}
	queueSequence, finishVisibility, err := s.reserveWakeVisibility(ctx, current.ConversationID)
	if err != nil {
		return out, err
	}
	defer finishVisibility()
	if published == nil {
		out.Wake, err = s.publishWakeFrame(context.WithoutCancel(ctx), producer, cmd, out.Wake, frame)
		if err != nil {
			return out, err
		}
		if err = s.appendJobWakeFact(context.WithoutCancel(ctx), cmd.Destination.ConversationID, jobWakeFact{Phase: "published", ResultID: record.ResultID, ItemID: out.Wake.WorkOriginID, Publication: &out}); err != nil {
			return out, err
		}
	} else {
		registerWorkOrigin(out.Wake.WorkOriginID, out.Wake.Producer, cmd.ProducerRevision, dispatchOrigin{kind: wakeActionDiscriminator, operationID: out.Wake.OperationID, target: cmd.Destination, binding: cmd.Binding, routeModel: cmd.RouteModel, input: cmd.Input})
	}
	f.mu.Lock()
	replay, guardErr := wakePublicationReplay(f, out.Wake, cmd)
	if guardErr != nil {
		f.mu.Unlock()
		return out, guardErr
	}
	if replay {
		f.mu.Unlock()
		return out, nil
	}
	s.publishWakeInbox(ctx, f, out.Wake.Producer, cmd, out.Wake, item)
	f.wakes[out.Wake.WorkOriginID] = &wakeRecord{admission: out.Wake, command: cmd, queueSequence: queueSequence}
	f.mu.Unlock()
	s.log.Info("conversation.job_result.published", "module", "conversation", "result_id", record.ResultID, "job_id", record.Result.Source.JobID, "wake_origin_id", out.Wake.WorkOriginID, "conversation_id", current.ConversationID, "recovered", prepared != nil)
	return out, nil
}
