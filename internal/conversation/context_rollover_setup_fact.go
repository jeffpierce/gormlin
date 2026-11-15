package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type rolloverSetupFactKey struct{}

type rolloverSetupFactAttempt struct {
	mu                 sync.Mutex
	conversation, name string
	value              json.RawMessage
	cause              error
	workspaceID        seam.OpaqueID
	workspace          *workspaceEntry
}

// The recorder observes only writes made with the rollover setup context. It
// retains evidence; it does not authorize a write or change the fact payload.
func recordRolloverSetupFactFailure(ctx context.Context, conversation, name string, raw []byte, err error) {
	attempt, _ := ctx.Value(rolloverSetupFactKey{}).(*rolloverSetupFactAttempt)
	var uncertain *TranscriptAppendError
	if attempt == nil || !errors.As(err, &uncertain) {
		return
	}
	attempt.mu.Lock()
	defer attempt.mu.Unlock()
	attempt.conversation, attempt.name = conversation, name
	attempt.value, attempt.cause = append(json.RawMessage(nil), raw...), err
}

func (s *Store) completeRolloverSuccessorRecorded(ctx context.Context, files *TranscriptFiles, fact rolloverFact, record *rolloverRecord) ([]string, error) {
	hub.mu.Lock()
	if record.setupFact == nil {
		record.setupFact = &rolloverSetupFactAttempt{}
	}
	attempt := record.setupFact
	hub.mu.Unlock()
	attempt.mu.Lock()
	conversation, name, value, cause := attempt.conversation, attempt.name, append(json.RawMessage(nil), attempt.value...), attempt.cause
	attempt.mu.Unlock()
	if err := retryRolloverWorkspace(attempt); err != nil {
		return nil, err
	}
	if cause != nil {
		found, err := reconcileTranscriptFact(context.WithoutCancel(ctx), conversation, name, value, cause, files)
		if err != nil {
			return nil, errors.Join(cause, err)
		}
		if found {
			notifyActivityContext(ctx, conversation)
		}
		attempt.mu.Lock()
		attempt.cause = nil
		attempt.mu.Unlock()
	}
	return s.completeRolloverSuccessor(context.WithValue(ctx, rolloverSetupFactKey{}, attempt), files, fact)
}
