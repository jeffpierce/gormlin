package conversation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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
	origins, err := s.childOriginList()
	if err != nil {
		return page, err
	}
	var scope map[seam.OpaqueID]bool
	if parentConversationID != "" {
		parents, scopeErr := recordedConversationPredecessorsTx(ctx, nil, parentConversationID)
		if scopeErr != nil {
			return page, scopeErr
		}
		scope = make(map[seam.OpaqueID]bool, len(parents))
		for _, id := range parents {
			scope[id] = true
		}
	}
	type item struct {
		rec              childOriginRecord
		created          string
		title            string
		metadataRevision int64
		parentMeta       string
	}
	list := make([]item, 0, limit+1)
	for _, rec := range origins {
		adm := rec.Admission
		created := adm.CreatedAt.UTC().Format(time.RFC3339Nano)
		if adm.Producer.PrincipalID != principal || (scope != nil && !scope[adm.Source.ConversationID]) {
			continue
		}
		if cursor.CreatedAt != "" && !(created > cursor.CreatedAt || (created == cursor.CreatedAt && string(adm.WorkOriginID) > string(cursor.WorkOriginID))) {
			continue
		}
		title, revision, parentMeta, metaErr := joinConversationMeta(ctx, adm.Child.ConversationID)
		if metaErr != nil {
			return page, metaErr
		}
		list = append(list, item{rec: rec, created: created, title: title, metadataRevision: revision, parentMeta: parentMeta})
		if len(list) > limit {
			break
		}
	}
	page.Available = true
	if len(list) > limit {
		list = list[:limit]
		last := list[len(list)-1]
		page.NextCursor, err = makeWorkerRosterCursor(workerRosterCursor{ParentConversationID: parentConversationID,
			CreatedAt: last.created, WorkOriginID: last.rec.Admission.WorkOriginID})
		if err != nil {
			return seam.WorkerRosterPage{}, err
		}
	}
	for _, x := range list {
		admission := x.rec.Admission
		row := seam.WorkerRosterRow{WorkOriginID: admission.WorkOriginID, AdmissionOperationID: admission.OperationID, ConversationID: admission.Child.ConversationID, StandingAgentID: admission.Child.StandingAgentID, ParentConversationID: admission.Source.ConversationID, RootConversationID: admission.RootConversationID, Title: x.title, MetadataRevision: x.metadataRevision, State: seam.WorkerRosterAdmitted, Reason: "child_admitted_no_invocation", CreatedAt: admission.CreatedAt}
		if rm := x.rec.Command.RouteModel; rm != nil {
			row.RequestedModel = rm.VendorModelID
		}
		row.Upstream = x.rec.Command.Upstream
		key, keyErr := producerKey(admission.Producer)
		if keyErr != nil {
			return seam.WorkerRosterPage{}, keyErr
		}
		inv, invErr := readLatestWorkInvocationTx(ctx, nil, key, admission.WorkOriginID, s.transcriptFiles)
		if invErr == nil {
			row.OperationID = inv.Invocation.Accepted.OperationID
			row.InvocationSequence = inv.Invocation.Sequence
			acceptedAt := inv.Invocation.CreatedAt
			row.AcceptedAt = &acceptedAt
			if inv.Invocation.Accepted.SelectedRouteModel != nil {
				row.ActualModel = inv.Invocation.Accepted.SelectedRouteModel.VendorModelID
			}
			if err := readOriginalWorkResultTx(ctx, nil, &inv, s.transcriptFiles); err != nil {
				return seam.WorkerRosterPage{}, err
			}
			producer, identity, _, openErr := s.OpenMessageWorkProducer(ctx, ctx, admission.Producer.ResourceID)
			if openErr != nil {
				missing, missingErr := false, error(nil)
				if errors.Is(openErr, sql.ErrNoRows) {
					missing, missingErr = workerRosterProducerResourceMissingTx(ctx, nil, principal, admission)
				}
				if missingErr != nil {
					return seam.WorkerRosterPage{}, missingErr
				}
				if !missing {
					return seam.WorkerRosterPage{}, openErr
				}
				operatorStop, factsErr := readWorkerRosterMissingParentFacts(ctx, s, nil, admission, &inv, &row)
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
			execution, executionErr := s.ReadWorkExecutionTx(ctx, nil, producer, admission.WorkOriginID)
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
					missing, missingErr = workerRosterProducerResourceMissingTx(ctx, nil, principal, admission)
				}
				if missingErr != nil {
					return seam.WorkerRosterPage{}, missingErr
				}
				if !missing {
					return seam.WorkerRosterPage{}, openErr
				}
				stop, stopErr := readChildStopForIdentityTx(ctx, nil, admission.Producer, admission.WorkOriginID)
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
			stop, stopErr := readChildStopTx(ctx, nil, producer, admission.WorkOriginID)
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
