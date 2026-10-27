package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// interruptedAdmissionAttempts bounds how long a send waits for an earlier
// operation's owner to be observed before refusing only that send.
const interruptedAdmissionAttempts = 20

type interruptedRetryError struct {
	Cause string
	Err   error
}

func (e interruptedRetryError) Error() string {
	return "conversation: interrupted settlement needs another observation"
}
func (e interruptedRetryError) Unwrap() error { return e.Err }

func interruptedPendingError(retry interruptedRetryError) error {
	return journalError(seam.CodeConversationBusy, "interrupted_settlement_pending",
		"The previous reply is still being reconciled ("+retry.Cause+"); try again in a moment.")
}

type interruptedIntent struct {
	operationID  string
	state        string
	originJSON   string
	commandJSON  string
	acceptedJSON string
}

func intentToInterrupted(in dispatchIntent) interruptedIntent {
	return interruptedIntent{operationID: in.OperationID, state: in.State, originJSON: in.OriginJSON,
		commandJSON: in.CommandJSON, acceptedJSON: in.AcceptedJSON}
}

// healActiveDispatch observes the owner of an active operation and settles it
// when the owner is gone. Intents live only in this process, so a previous
// process's operations do not exist; this settles one whose owner stopped
// without a result.
func (s *Store) healActiveDispatch(ctx context.Context, operationID string) (bool, error) {
	in, ok := dispatchIntentFor(operationID)
	if !ok || !in.Active {
		return true, nil
	}
	intent := intentToInterrupted(in)
	parked, err := s.retainedPolicyParkTx(ctx, nil, seam.OpaqueID(intent.operationID))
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
	if err := settleInterruptedTx(ctx, nil, intent, source, causeType, causeMessage, s.transcriptFiles); err != nil {
		return false, interruptedRetryError{Cause: "settlement_write_failed", Err: err}
	}
	s.log.Warn("conversation.dispatch.interrupted_settled", "module", "conversation", "operation_id", intent.operationID,
		"prior_state", intent.state, "cause_type", causeType)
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
		executor, claimed, claimErr := policyExecutionEndpointTx(ctx, nil, seam.OpaqueID(intent.operationID))
		if claimErr != nil {
			return false, "", "", "", interruptedRetryError{Cause: "policy_executor_read_failed", Err: claimErr}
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
	if origin.Endpoint != *s.currentEndpoint {
		// An endpoint of another process cannot own an in-process intent.
		return true, "conversation.restart", "host_stopped_during_turn",
			"Gormlin stopped while this reply was in progress.", nil
	}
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

// settleInterruptedTx ends an operation whose owner is gone. Streaming lived
// in memory, so nothing of the unfinished turn is committed: the transcript
// keeps only committed pairs, and the operation is closed as uncertain.
func settleInterruptedTx(_ context.Context, _ *ledger.WriteTx, intent interruptedIntent, source, causeType, causeMessage string, _ ...*TranscriptFiles) error {
	in, ok := dispatchIntentFor(intent.operationID)
	if !ok {
		return errors.New("interrupted operation " + intent.operationID + " has no in-process intent")
	}
	if !in.Active {
		return nil
	}
	now := time.Now().UTC()
	updateDispatchIntent(intent.operationID, func(d *dispatchIntent) {
		d.Active, d.State, d.TerminalAt, d.TerminalReason = false, string(seam.OutcomeUncertain), &now, fmt.Sprintf("%s/%s", source, causeType)
	})
	_ = causeMessage
	return nil
}
