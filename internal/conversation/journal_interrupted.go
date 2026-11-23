package conversation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// interruptedRetryError is an ordinary error: the host's operation registry
// could not be asked whether an earlier operation is still running. Callers
// return it with its cause; nothing waits and polls on it.
type interruptedRetryError struct {
	Cause string
	Err   error
}

func (e interruptedRetryError) Error() string {
	if e.Err != nil {
		return "conversation: could not check whether the earlier operation is still running (" + e.Cause + "): " + e.Err.Error()
	}
	return "conversation: could not check whether the earlier operation is still running (" + e.Cause + ")"
}
func (e interruptedRetryError) Unwrap() error { return e.Err }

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
	parked, err := s.retainedPolicyPark(ctx, seam.OpaqueID(intent.operationID))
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
	if err := settleInterrupted(ctx, intent, source, causeType, causeMessage, s.transcriptFiles); err != nil {
		return false, interruptedRetryError{Cause: "settlement_write_failed", Err: err}
	}
	s.log.Info("conversation.dispatch.interrupted_settled", "module", "conversation", "receipt", true, "operation_id", intent.operationID,
		"prior_state", intent.state, "cause_type", causeType)
	return true, nil
}

func (s *Store) interruptedOwner(ctx context.Context, intent interruptedIntent) (bool, string, string, string, error) {

	// Dispatch intents are process-local. A different endpoint can be another
	// viewer in this same host, including one that has since disconnected; it
	// is not evidence that the operation owner or host stopped. The activity
	// reader is the authority for the exact in-process operation.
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

// settleInterrupted ends an operation whose owner is gone. Streaming lived
// in memory, so nothing of the unfinished turn is committed: the transcript
// keeps only committed pairs, and the operation is closed as uncertain.
func settleInterrupted(_ context.Context, intent interruptedIntent, source, causeType, causeMessage string, _ ...*TranscriptFiles) error {
	in, ok := dispatchIntentFor(intent.operationID)
	if !ok {
		return errors.New("interrupted operation " + intent.operationID + " has no in-process intent")
	}
	if !in.Active {
		return nil
	}
	now := time.Now().UTC()
	updateDispatchIntent(intent.operationID, func(d *dispatchIntent) {
		d.Active, d.State, d.TerminalAt, d.TerminalReason = false, string(seam.OutcomeInterrupted), &now, fmt.Sprintf("%s/%s", source, causeType)
	})
	_ = causeMessage
	return nil
}
