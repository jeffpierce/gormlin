package conversation

import (
	"context"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// AdoptLegacyInbox moves still-unconsumed legacy sources into the sole inbox.
// Historical tables remain receipts; neither is an active delivery queue.
func (s *Store) AdoptLegacyInbox(ctx context.Context, endpoint seam.SurfaceEndpoint) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = requireEndpointTx(ctx, tx, endpoint); err != nil {
		return err
	}
	if err = s.adoptWakeInboxTx(ctx, tx, endpoint); err != nil {
		return err
	}
	if err = s.adoptSteerInboxTx(ctx, tx, endpoint); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) adoptWakeInboxTx(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint) error {
	rows, err := tx.Query(ctx, `SELECT w.result_json,w.accepted_command_json,p.state,COALESCE(p.provider_operation_id,''),
 EXISTS(SELECT 1 FROM wake_stop_intents stop WHERE stop.wake_work_origin_id=w.work_origin_id),
 COALESCE((SELECT operation_id FROM work_invocations inv WHERE inv.work_origin_id=w.work_origin_id),'')
 FROM pending_wakes p JOIN work_origins w ON w.work_origin_id=p.work_origin_id
 WHERE w.principal_id=? AND NOT EXISTS(SELECT 1 FROM conversation_inbox i WHERE i.item_id=w.work_origin_id)
 ORDER BY w.created_at,p.wake_sequence,w.rowid`, endpoint.PrincipalID)
	if err != nil {
		return err
	}
	type legacy struct {
		receipt, command, state, operation, invocation string
		stopped                                        bool
	}
	var sources []legacy
	for rows.Next() {
		var x legacy
		if err = rows.Scan(&x.receipt, &x.command, &x.state, &x.operation, &x.stopped, &x.invocation); err != nil {
			rows.Close()
			return err
		}
		sources = append(sources, x)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, source := range sources {
		var wake seam.WakeAdmission
		var canonical canonicalWakeCommand
		if json.Unmarshal([]byte(source.receipt), &wake) != nil || json.Unmarshal([]byte(source.command), &canonical) != nil || wake.SchemaVersion != seam.WakeAdmissionSchema || canonical.Action != wakeActionDiscriminator {
			return admissionProtocol("inbox_legacy_wake_corrupt", "A retained legacy wake could not be read; it was not discarded or replayed.")
		}
		if e := legacyWakeInboxSourceTx(ctx, tx, wake, &canonical.WakeCreateCommand); e != nil {
			return e
		}
		sequence, e := nextInboxSequenceTx(ctx, tx)
		if e != nil {
			return e
		}
		if e = insertWakeInboxTx(ctx, tx, wake.Producer, canonical.WakeCreateCommand, wake, sequence); e != nil {
			return e
		}
		state, cause, operation := "pending", "legacy_wake_adopted", seam.OpaqueID("")
		var attempt seam.OpaqueID
		if source.stopped {
			state, cause = "removed", "source_withdrawn"
		} else if source.invocation != "" {
			operation = seam.OpaqueID(source.invocation)
			handoff, e := dispatchHandoffTx(ctx, tx, operation, "")
			if e != nil {
				return e
			}
			state, cause, attempt = handoff.state, handoff.cause, handoff.attempt
			if state == "pending" {
				operation = ""
			} else if state == "preparing" {
				cause = "legacy_wake_owner_unsettled"
			}
		} else if source.state != "pending" || source.operation != "" {
			state, cause, operation = "failed", "provider_handoff_uncertain", seam.OpaqueID(source.operation)
		}
		if _, e = tx.Exec(ctx, `UPDATE conversation_inbox SET state=?,cause=?,operation_id=?,delivery_attempt_id=?,boundary=CASE WHEN ?='' THEN '' ELSE 'next_turn' END WHERE item_id=?`, state, cause, operation, attempt, operation, wake.WorkOriginID); e != nil {
			return e
		}
		s.log.Info("conversation.inbox.legacy_adopted", "module", "conversation", "item_id", wake.WorkOriginID, "origin", "wake", "state", state, "cause_type", cause, "operation_id", operation)
	}
	return nil
}

func (s *Store) adoptSteerInboxTx(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint) error {
	rows, err := tx.Query(ctx, `SELECT command_id,text,actor_json,operation_id,created_at,COALESCE(handed_at,''),delivery_usage_attempt_id,state
 FROM live_control_commands c WHERE c.principal_id=? AND c.action='steer' AND c.state IN ('queued','effect_reserved','issued','uncertain')
 AND c.queue_sequence>0 AND NOT EXISTS(SELECT 1 FROM conversation_inbox i WHERE i.item_id=c.command_id)
 ORDER BY c.created_at,c.queue_sequence,c.rowid`, endpoint.PrincipalID)
	if err != nil {
		return err
	}
	type legacy struct{ id, text, actor, operation, created, handed, attempt, state string }
	var sources []legacy
	for rows.Next() {
		var x legacy
		if err = rows.Scan(&x.id, &x.text, &x.actor, &x.operation, &x.created, &x.handed, &x.attempt, &x.state); err != nil {
			rows.Close()
			return err
		}
		sources = append(sources, x)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, source := range sources {
		accepted, origin, e := readAcceptedDispatch(ctx, tx, seam.OpaqueID(source.operation))
		if e != nil {
			return e
		}
		principal := origin.Endpoint.PrincipalID
		if origin.Work != nil {
			principal = origin.Work.Producer.PrincipalID
		}
		if principal != endpoint.PrincipalID {
			return producerUnavailable("inbox_legacy_principal")
		}
		var actor seam.LiveControlActor
		if json.Unmarshal([]byte(source.actor), &actor) != nil {
			return admissionProtocol("inbox_legacy_actor", "A retained legacy steering actor could not be read.")
		}
		kind, ref := "agent", string(actor.StandingAgentID)
		if actor.Endpoint != nil {
			kind, ref = "operator", ""
		}
		content := seam.TextContent(source.text)
		command := seam.SendCommand{Envelope: seam.Envelope{SchemaVersion: seam.SchemaSendCommand}, CommandID: seam.OpaqueID(source.id),
			StandingAgentID: accepted.StandingAgentID, ConversationID: accepted.ConversationID, ConversationHeadID: accepted.ConversationHeadID,
			ExpectedConversationGeneration: accepted.ExpectedConversationGeneration, MessageID: seam.NewOpaqueID(), MessageGeneration: seam.FirstMessageGeneration,
			Input: content, Stream: true, ModelBindingID: accepted.SelectedBinding.ModelBindingID, ExecutionMode: accepted.SelectedBinding.ExecutionMode}
		if accepted.SelectedRouteModel != nil {
			choice := accepted.SelectedRouteModel.RouteModelIntent
			command.RouteModel = &choice
			command.ModelBindingID = ""
		}
		body, e := json.Marshal(content)
		if e != nil {
			return e
		}
		send, e := json.Marshal(command)
		if e != nil {
			return e
		}
		sequence, e := nextInboxSequenceTx(ctx, tx)
		if e != nil {
			return e
		}
		state, cause, op := "pending", "legacy_steer_adopted", ""
		attempt := seam.OpaqueID(source.attempt)
		if source.handed != "" {
			state, cause, op = "failed", "provider_handoff_uncertain", source.operation
		} else if source.attempt != "" || source.state != "queued" {
			handoff, e := dispatchHandoffTx(ctx, tx, seam.OpaqueID(source.operation), seam.OpaqueID(source.attempt))
			if e != nil {
				return e
			}
			state, cause, attempt = handoff.state, handoff.cause, handoff.attempt
			if state != "pending" {
				op = source.operation
			}
		}
		if _, e = tx.Exec(ctx, `INSERT INTO conversation_inbox(item_id,conversation_id,principal_id,origin,source_ref,content_json,send_json,state,revision,created_at,arrival_sequence,cause,operation_id,delivery_attempt_id)
 VALUES(?,?,?,?,?,?,?,?,1,?,?,?,?,?)`, source.id, accepted.ConversationID, principal, kind, ref, string(body), string(send), state, source.created, sequence, cause, op, attempt); e != nil {
			return e
		}
		item, e := scanInbox(tx.QueryRow(ctx, "SELECT "+inboxColumns+" FROM conversation_inbox WHERE item_id=?", source.id))
		if e != nil {
			return e
		}
		if e = finishInboxControlTx(ctx, tx, item); e != nil {
			return e
		}
		s.log.Info("conversation.inbox.legacy_adopted", "module", "conversation", "item_id", source.id, "origin", kind, "state", state, "cause_type", cause)
	}
	return nil
}
