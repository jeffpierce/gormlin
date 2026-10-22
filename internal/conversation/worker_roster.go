package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const workerRosterMaxPage = 50

func (s *Store) ReadWorkerRoster(ctx context.Context, principal, parentConversationID seam.OpaqueID, rawCursor string, limit int) (seam.WorkerRosterPage, error) {
	page := seam.WorkerRosterPage{Rows: []seam.WorkerRosterRow{}, ObservedAt: time.Now().UTC()}
	if s == nil || s.ledger == nil || principal == "" || limit < 1 || limit > workerRosterMaxPage {
		return page, fmt.Errorf("worker roster read requires a principal and page size 1..%d", workerRosterMaxPage)
	}
	cursor, err := parseWorkerRosterCursor(rawCursor, parentConversationID)
	if err != nil {
		return page, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return page, err
	}
	defer tx.Close()
	query := `SELECT w.work_origin_id,w.operation_id,w.result_json,w.accepted_command_json,w.created_at,
	 w.child_conversation_id,w.child_standing_agent_id,w.source_conversation_id,w.root_conversation_id,
	 m.title,m.metadata_revision,COALESCE(m.parent_conversation_id,''),''
	 FROM work_origins w JOIN conversation_metadata m ON m.conversation_id=w.child_conversation_id
	 WHERE w.principal_id=? AND w.origin_kind='child'`
	args := []any{string(principal)}
	if parentConversationID != "" {
		parents, scopeErr := recordedConversationPredecessorsTx(ctx, tx, parentConversationID)
		if scopeErr != nil {
			return page, scopeErr
		}
		placeholders := make([]string, len(parents))
		for i, id := range parents {
			placeholders[i] = "?"
			args = append(args, string(id))
		}
		query += ` AND w.source_conversation_id IN (` + strings.Join(placeholders, ",") + `)`
	}
	query += ` AND (?='' OR w.created_at>? OR (w.created_at=? AND w.work_origin_id>?)) ORDER BY w.created_at,w.work_origin_id LIMIT ?`
	args = append(args, cursor.CreatedAt, cursor.CreatedAt, cursor.CreatedAt, string(cursor.WorkOriginID), limit+1)
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return page, err
	}
	type item struct {
		origin, admission, receipt, command, created, conversation, agent, parent, root, title, parentMeta string
		metadataRevision                                                                                   int64
		upstream                                                                                           sql.NullString
	}
	list := make([]item, 0, limit+1)
	for rows.Next() {
		var x item
		if err := rows.Scan(&x.origin, &x.admission, &x.receipt, &x.command, &x.created, &x.conversation, &x.agent, &x.parent, &x.root, &x.title, &x.metadataRevision, &x.parentMeta, &x.upstream); err != nil {
			rows.Close()
			return page, err
		}
		list = append(list, x)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return page, err
	}
	rows.Close()
	page.Available = true
	if len(list) > limit {
		list = list[:limit]
		last := list[len(list)-1]
		page.NextCursor, err = makeWorkerRosterCursor(workerRosterCursor{ParentConversationID: parentConversationID,
			CreatedAt: last.created, WorkOriginID: seam.OpaqueID(last.origin)})
		if err != nil {
			return seam.WorkerRosterPage{}, err
		}
	}
	for _, x := range list {
		var admission seam.ChildAdmission
		if len(x.receipt) > maxJournalPayload || json.Unmarshal([]byte(x.receipt), &admission) != nil || admission.WorkOriginID != seam.OpaqueID(x.origin) {
			return seam.WorkerRosterPage{}, admissionProtocol("worker_roster_receipt", "A retained child receipt is inconsistent.")
		}
		t, err := time.Parse(time.RFC3339Nano, x.created)
		if err != nil {
			return seam.WorkerRosterPage{}, err
		}
		row := seam.WorkerRosterRow{WorkOriginID: seam.OpaqueID(x.origin), AdmissionOperationID: seam.OpaqueID(x.admission), ConversationID: seam.OpaqueID(x.conversation), StandingAgentID: seam.OpaqueID(x.agent), ParentConversationID: seam.OpaqueID(x.parent), RootConversationID: seam.OpaqueID(x.root), Title: x.title, MetadataRevision: x.metadataRevision, State: seam.WorkerRosterAdmitted, Reason: "child_admitted_no_invocation", CreatedAt: t}
		var cmd struct {
			RouteModel *seam.RouteModelCoordinate   `json:"route_model"`
			Binding    seam.WorkBindingIntent       `json:"binding"`
			Upstream   *seam.UpstreamWorkCoordinate `json:"upstream"`
		}
		if len(x.command) > maxJournalPayload || json.Unmarshal([]byte(x.command), &cmd) != nil {
			return seam.WorkerRosterPage{}, admissionProtocol("worker_roster_command", "A retained child command is inconsistent.")
		}
		if cmd.RouteModel != nil {
			row.RequestedModel = cmd.RouteModel.VendorModelID
		}
		row.Upstream = cmd.Upstream
		key, keyErr := producerKey(admission.Producer)
		if keyErr != nil {
			return seam.WorkerRosterPage{}, keyErr
		}
		inv, invErr := readLatestWorkInvocationTx(ctx, tx, key, admission.WorkOriginID, s.transcriptFiles)
		if invErr == nil {
			row.OperationID = inv.Invocation.Accepted.OperationID
			row.InvocationSequence = inv.Invocation.Sequence
			acceptedAt := inv.Invocation.CreatedAt
			row.AcceptedAt = &acceptedAt
			if inv.Invocation.Accepted.SelectedRouteModel != nil {
				row.ActualModel = inv.Invocation.Accepted.SelectedRouteModel.VendorModelID
			}
			if err := readOriginalWorkResultTx(ctx, tx, &inv, s.transcriptFiles); err != nil {
				return seam.WorkerRosterPage{}, err
			}
			producer, identity, _, openErr := s.OpenMessageWorkProducer(ctx, ctx, admission.Producer.ResourceID)
			if openErr != nil {
				missing, missingErr := false, error(nil)
				if errors.Is(openErr, sql.ErrNoRows) {
					missing, missingErr = workerRosterProducerResourceMissingTx(ctx, tx, principal, admission)
				}
				if missingErr != nil {
					return seam.WorkerRosterPage{}, missingErr
				}
				if !missing {
					return seam.WorkerRosterPage{}, openErr
				}
				operatorStop, factsErr := readWorkerRosterMissingParentFacts(ctx, s, tx, admission, &inv, &row)
				if factsErr != nil {
					return seam.WorkerRosterPage{}, factsErr
				}
				if inv.Invocation.Result != nil {
					projectRosterTerminal(&row, inv.Invocation.Result, inv.Invocation.TerminalAt)
				} else {
					row.State = seam.WorkerRosterUnknown
					row.Reason = "no_live_observation"
				}
				observeRosterActivity(ctx, s, &row)
				projectRosterOperatorStop(&row, inv.Invocation.Result, operatorStop, row.RolloverCommandID, true)
				page.Rows = append(page.Rows, row)
				continue
			}
			if identity != admission.Producer {
				return seam.WorkerRosterPage{}, producerUnavailable("worker_roster_producer_identity")
			}
			execution, executionErr := s.ReadWorkExecutionTx(ctx, tx, producer, admission.WorkOriginID)
			if executionErr != nil && !isExecutionEnrollmentMissing(executionErr) {
				return seam.WorkerRosterPage{}, executionErr
			}
			if executionErr == nil {
				currentTarget := execution.CurrentTarget
				row.CurrentTarget = &currentTarget
				row.RolloverPending = execution.RolloverPending
				row.RolloverCommandID = execution.RolloverCommandID
			}
			if inv.Invocation.Result != nil {
				projectRosterTerminal(&row, inv.Invocation.Result, inv.Invocation.TerminalAt)
			} else {
				row.State = seam.WorkerRosterUnknown
				row.Reason = "no_live_observation"
			}
			observeRosterActivity(ctx, s, &row)
			if executionErr == nil && execution.OperatorStop != nil {
				projectRosterOperatorStop(&row, inv.Invocation.Result, execution.OperatorStop, execution.RolloverCommandID, false)
			}
		} else if isWorkInvocationMissing(invErr) {
			if admission.Producer.PrincipalID != principal {
				return seam.WorkerRosterPage{}, producerUnavailable("worker_roster_principal")
			}
			producer, identity, _, openErr := s.OpenMessageWorkProducer(ctx, ctx, admission.Producer.ResourceID)
			if openErr != nil {
				missing, missingErr := false, error(nil)
				if errors.Is(openErr, sql.ErrNoRows) {
					missing, missingErr = workerRosterProducerResourceMissingTx(ctx, tx, principal, admission)
				}
				if missingErr != nil {
					return seam.WorkerRosterPage{}, missingErr
				}
				if !missing {
					return seam.WorkerRosterPage{}, openErr
				}
				stop, stopErr := readChildStopForIdentityTx(ctx, tx, admission.Producer, admission.WorkOriginID)
				if stopErr != nil {
					return seam.WorkerRosterPage{}, stopErr
				}
				if stop != nil {
					projectRosterPreAdmissionStop(&row, stop)
				} else {
					row.State = seam.WorkerRosterUnknown
					row.Reason = "producer_resource_missing"
				}
				page.Rows = append(page.Rows, row)
				continue
			}
			if identity != admission.Producer {
				return seam.WorkerRosterPage{}, producerUnavailable("worker_roster_producer_identity")
			}
			stop, stopErr := readChildStopTx(ctx, tx, producer, admission.WorkOriginID)
			if stopErr != nil {
				return seam.WorkerRosterPage{}, stopErr
			}
			projectRosterPreAdmissionStop(&row, stop)
		} else {
			return seam.WorkerRosterPage{}, invErr
		}
		page.Rows = append(page.Rows, row)
	}
	return page, nil
}

func isExecutionEnrollmentMissing(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Type == "execution_enrollment_missing"
}

func rosterActiveState(state seam.ActiveWorkState) seam.WorkerRosterState {
	switch state {
	case seam.ActiveWorkQueued:
		return seam.WorkerRosterQueued
	case seam.ActiveWorkRunning:
		return seam.WorkerRosterRunning
	case seam.ActiveWorkOperatorWait:
		return seam.WorkerRosterOperatorWait
	case seam.ActiveWorkCancelling:
		return seam.WorkerRosterCancelling
	default:
		return seam.WorkerRosterUnknown
	}
}
func rosterOutcome(outcome seam.Outcome) seam.WorkerRosterState {
	switch outcome {
	case seam.OutcomeCompleted:
		return seam.WorkerRosterCompleted
	case seam.OutcomeFailed:
		return seam.WorkerRosterFailed
	case seam.OutcomeCancelled:
		return seam.WorkerRosterCancelled
	case seam.OutcomeHeld:
		return seam.WorkerRosterHeld
	case seam.OutcomeUncertain:
		return seam.WorkerRosterUncertain
	default:
		return seam.WorkerRosterUnknown
	}
}
