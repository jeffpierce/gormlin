package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

type interruptedRetryError struct {
	Cause string
	Err   error
}

func (e interruptedRetryError) Error() string {
	return "conversation: interrupted settlement needs another observation"
}
func (e interruptedRetryError) Unwrap() error { return e.Err }

type interruptedIntent struct {
	operationID  string
	state        string
	originJSON   string
	commandJSON  string
	acceptedJSON string
}

func (s *Store) healActiveDispatch(ctx context.Context, operationID string) (bool, error) {
	read, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return false, err
	}
	var intent interruptedIntent
	err = read.QueryRow(ctx, `SELECT operation_id,state,origin_json,command_json,accepted_json FROM dispatch_intents
		WHERE active=1 AND (?='' OR operation_id=?) ORDER BY accepted_at,operation_id LIMIT 1`, operationID, operationID).
		Scan(&intent.operationID, &intent.state, &intent.originJSON, &intent.commandJSON, &intent.acceptedJSON)
	var parked bool
	if err == nil {
		parked, err = s.retainedPolicyParkTx(ctx, read, seam.OpaqueID(intent.operationID))
	}
	closeErr := read.Close()
	if closeErr != nil {
		return false, closeErr
	}
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if parked {
		return false, nil
	}
	settle, source, causeType, causeMessage, err := s.interruptedOwner(ctx, intent)
	if err != nil {
		return false, err
	}
	if !settle {
		return false, nil
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var latest interruptedIntent
	err = tx.QueryRow(ctx, `SELECT operation_id,state,origin_json,command_json,accepted_json FROM dispatch_intents WHERE operation_id=? AND active=1`, operationID).
		Scan(&latest.operationID, &latest.state, &latest.originJSON, &latest.commandJSON, &latest.acceptedJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	intent = latest
	// Owner observation happened outside this writer. A new park may have
	// committed meanwhile; qualify it again before any terminal settlement.
	if parked, err := s.retainedPolicyParkTx(ctx, tx, seam.OpaqueID(intent.operationID)); err != nil {
		return false, err
	} else if parked {
		return false, nil
	}
	if err := settleInterruptedTx(ctx, tx, intent, source, causeType, causeMessage, s.transcriptFiles); err != nil {
		return false, interruptedRetryError{Cause: "settlement_write_failed", Err: err}
	}
	if err := tx.Commit(); err != nil {
		return false, interruptedRetryError{Cause: "settlement_commit_failed", Err: err}
	}
	s.log.Warn("conversation.dispatch.interrupted_settled", "module", "conversation", "operation_id", intent.operationID,
		"prior_state", intent.state, "cause_type", causeType, "receipt", true)
	return true, nil
}

func (s *Store) interruptedOwner(ctx context.Context, intent interruptedIntent) (bool, string, string, string, error) {
	var origin struct {
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}
	if err := json.Unmarshal([]byte(intent.originJSON), &origin); err != nil {
		return false, "", "", "", interruptedRetryError{Cause: "origin_invalid", Err: err}
	}
	if origin.Endpoint.EndpointID == "" || origin.Endpoint.Generation == 0 {
		return false, "", "", "", interruptedRetryError{Cause: "owner_identity_missing"}
	}
	if s.policyParksEnabled {
		read, err := s.ledger.BeginRead(ctx)
		if err != nil {
			return false, "", "", "", err
		}
		executor, claimed, claimErr := policyExecutionEndpointTx(ctx, read, seam.OpaqueID(intent.operationID))
		closeErr := read.Close()
		if err = errors.Join(claimErr, closeErr); err != nil {
			return false, "", "", "", interruptedRetryError{Cause: "policy_executor_read_failed", Err: err}
		}
		if claimed {
			if executor.PrincipalID != origin.Endpoint.PrincipalID {
				return false, "", "", "", interruptedRetryError{Cause: "policy_executor_principal_mismatch"}
			}
			origin.Endpoint = executor
		}
	}
	if s.currentEndpoint == nil {
		return false, "", "", "", interruptedRetryError{Cause: "current_endpoint_missing"}
	}
	if origin.Endpoint == *s.currentEndpoint {
		if s.dispatchActivityReader == nil {
			return false, "", "", "", interruptedRetryError{Cause: "dispatch_activity_unavailable"}
		}
		active, err := s.dispatchActivityReader.IsOperationActive(ctx, seam.OpaqueID(intent.operationID))
		if err != nil {
			return false, "", "", "", interruptedRetryError{Cause: "dispatch_activity_failed", Err: err}
		}
		if active {
			return false, "", "", "", nil
		}
		return true, "conversation.journal", "dispatch_not_in_flight", "The prior operation is no longer active in this host.", nil
	}
	read, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return false, "", "", "", err
	}
	identity, known, err := endpointProcessTx(ctx, read, origin.Endpoint)
	closeErr := read.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return false, "", "", "", interruptedRetryError{Cause: "owner_identity_read_failed", Err: err}
	}
	observation := s.observeOwner(ctx, orphanCandidate{owner: origin.Endpoint, identity: identity, identityKnown: known})
	if observation.State == "alive" {
		return false, "", "", "", nil
	}
	if observation.State != "dead" {
		return false, "", "", "", interruptedRetryError{Cause: "owner_observation_" + observation.Reason}
	}
	return true, "conversation.restart", "host_stopped_during_turn",
		fmt.Sprintf("Gormlin stopped while this reply was in progress (previous process %d not running).", identity.PID), nil
}

func settleInterruptedTx(ctx context.Context, tx *ledger.WriteTx, intent interruptedIntent, source, causeType, causeMessage string, fileStores ...*TranscriptFiles) error {
	var durableState string
	err := tx.QueryRow(ctx, `SELECT state FROM dispatch_intents WHERE operation_id=?`, intent.operationID).Scan(&durableState)
	if err != nil {
		return err
	}
	if durableState == "recovered_completed" || durableState == "abandoned_terminal" || durableState == "abandoned_unknown" {
		_, err := tx.Exec(ctx, `UPDATE dispatch_intents SET active=0 WHERE operation_id=?`, intent.operationID)
		return err
	}
	var operationState string
	err = tx.QueryRow(ctx, `SELECT state FROM operations WHERE operation_id=?`, intent.operationID).Scan(&operationState)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if operationState == "completed" || operationState == "failed" || operationState == "cancelled" || operationState == "uncertain" {
		_, err := tx.Exec(ctx, `UPDATE dispatch_intents SET active=0 WHERE operation_id=?`, intent.operationID)
		return err
	}
	var cmd seam.SendCommand
	var accepted seam.Accepted
	if err := json.Unmarshal([]byte(intent.commandJSON), &cmd); err != nil {
		return fmt.Errorf("decode interrupted command: %w", err)
	}
	if err := json.Unmarshal([]byte(intent.acceptedJSON), &accepted); err != nil {
		return fmt.Errorf("decode interrupted acceptance: %w", err)
	}
	now := time.Now().UTC()
	if accepted.ReceiptID == "" {
		accepted.ReceiptID = seam.OpaqueID("interrupted-receipt-" + intent.operationID)
	}
	typed := seam.TypedError{Code: seam.CodeStreamTerminalLost, Phase: seam.PhaseStream,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationOperatorAttention,
		Message:         "This reply ended before a final result. The next message can continue from committed conversation history.",
		UnderlyingCause: seam.UnderlyingCause{Source: source, Type: causeType, Message: causeMessage}}
	resultEnvelope := accepted.Envelope
	resultEnvelope.SchemaVersion = seam.SchemaResult
	resultEnvelope.CreatedAt = now
	receiptEnvelope := accepted.Envelope
	receiptEnvelope.SchemaVersion = seam.SchemaReceipt
	receiptEnvelope.CreatedAt = now
	var actual *seam.BindingCoordinate
	var actualModel *seam.RouteModelCoordinate
	if intent.state == "started" {
		binding := accepted.SelectedBinding
		actual = &binding
		actualModel = accepted.SelectedRouteModel
	}
	result := seam.Result{Envelope: resultEnvelope, StandingAgentID: cmd.StandingAgentID,
		ConversationID: cmd.ConversationID, MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration,
		Outcome: seam.OutcomeUncertain, ConversationHeadID: cmd.ConversationHeadID,
		ConversationGeneration: cmd.ExpectedConversationGeneration, ActualBinding: actual,
		ActualRouteModel: actualModel, RequestSettings: seam.CloneModelRequestSettings(accepted.RequestSettings), ReceiptID: accepted.ReceiptID, Error: &typed}
	receipt := seam.Receipt{Envelope: receiptEnvelope, ReceiptID: accepted.ReceiptID, CommandID: cmd.CommandID,
		Outcome: seam.OutcomeUncertain, AgentDefinition: accepted.AgentDefinition,
		NativeCatalogRefresh: accepted.NativeCatalogRefresh, IntendedBinding: accepted.SelectedBinding,
		IntendedRouteModel: accepted.SelectedRouteModel, ActualBinding: actual, ActualRouteModel: actualModel,
		RequestSettings: seam.CloneModelRequestSettings(accepted.RequestSettings),
		Billing:         seam.Billing{ObservedClassification: "unknown", EvidenceKind: "restart settlement has no provider billing signal"},
		Fallback:        seam.Fallback{Decision: string(seam.FallbackNotApplicable)},
		Resumption:      seam.Resumption{Status: "uncertain", Decision: string(seam.ResumptionReconcileBeforeRetry)}, Error: &typed}
	handoff, err := dispatchHandoffTx(ctx, tx, seam.OpaqueID(intent.operationID), "")
	if err != nil {
		return err
	}
	var files *TranscriptFiles
	if len(fileStores) > 0 {
		files = fileStores[0]
	}
	generation := int64(cmd.ExpectedConversationGeneration)
	if handoff.possibleEffect {
		generation++ // the pair commit writes its result at the new head
	}
	synced, err := reuseSyncedSettlement(ctx, files, &result, &receipt, generation)
	if err != nil {
		return err
	}
	if synced.found {
		now = synced.stamp
	}
	if handoff.possibleEffect {
		return commitInterruptedPairTx(ctx, tx, cmd, result, receipt, !synced.found || synced.working, fileStores...)
	}
	receiptJSON, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	terminalAt := now.Format(time.RFC3339Nano)
	if _, err := tx.Exec(ctx, `INSERT INTO operations(operation_id,command_id,conversation_id,message_id,state,accepted_at,terminal_at,config_revision)
		VALUES(?,?,?,?, 'uncertain',?,?,?) ON CONFLICT(operation_id) DO UPDATE SET state='uncertain',terminal_at=excluded.terminal_at`,
		intent.operationID, cmd.CommandID, cmd.ConversationID, cmd.MessageID, accepted.CreatedAt.UTC().Format(time.RFC3339Nano), terminalAt, revisionValue(accepted.ConfigRevision)); err != nil {
		return err
	}
	var existingReceipt int
	err = tx.QueryRow(ctx, `SELECT count(*) FROM receipts WHERE operation_id=?`, intent.operationID).Scan(&existingReceipt)
	if err != nil {
		return err
	}
	if existingReceipt == 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO receipts(receipt_id,operation_id,receipt_json,outcome,created_at) VALUES(?,?,?,?,?)`,
			accepted.ReceiptID, intent.operationID, string(receiptJSON), string(seam.OutcomeUncertain), terminalAt); err != nil {
			return err
		}
		if err := usage.LinkReceipt(ctx, tx, receiptJSON); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE provider_attempts SET state='interrupted' WHERE operation_id=? AND state='pending'`, intent.operationID); err != nil {
		return err
	}
	if err := appendTerminalResultWithFilesTx(ctx, tx, result, files, "", result.SentKeyframe, result.HostPromptAppends); err != nil {
		return err
	}
	return settleDispatchIntentTx(ctx, tx, intent.operationID, string(seam.OutcomeUncertain))
}
