package conversation

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type rolloverSetupFactKey struct{}

// rolloverSetupFactAttempt keeps the successor workspace a rollover setup
// meant to write (context_rollover_setup_workspace.go), so a retry writes it.
type rolloverSetupFactAttempt struct {
	mu          sync.Mutex
	workspaceID seam.OpaqueID
	workspace   *workspaceEntry
}

func (s *Store) completeRolloverSuccessorRecorded(ctx context.Context, files *TranscriptFiles, fact rolloverFact, record *rolloverRecord) ([]string, error) {
	hub.mu.Lock()
	if record.setupFact == nil {
		record.setupFact = &rolloverSetupFactAttempt{}
	}
	attempt := record.setupFact
	hub.mu.Unlock()
	if err := retryRolloverWorkspace(attempt); err != nil {
		return nil, err
	}
	return s.completeRolloverSuccessor(context.WithValue(ctx, rolloverSetupFactKey{}, attempt), files, fact)
}
