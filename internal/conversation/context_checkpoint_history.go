package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/contextsummary"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Newest-covered ordering is independent of append order. At most one
// checkpoint and one competing error are retained while scanning.
func checkpointNewer(a, b checkpointHeader) bool {
	if a.CoveredGeneration != b.CoveredGeneration {
		return a.CoveredGeneration > b.CoveredGeneration
	}
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.After(b.CreatedAt)
	}
	return a.ID > b.ID
}

func decodeCheckpoint(raw []byte) (seam.ContextCheckpoint, error) {
	var cp seam.ContextCheckpoint
	if err := json.Unmarshal(raw, &cp); err != nil {
		return cp, fmt.Errorf("conversation: decode context checkpoint record: %w", err)
	}
	return cp, nil
}

func latestSavedCheckpoint(ctx context.Context, l *homes.Homes, log *slog.Logger, id seam.OpaqueID, through int) (*seam.ContextCheckpoint, error) {
	var best *seam.ContextCheckpoint
	var bestHeader checkpointHeader
	err := scanCheckpointHistory(ctx, l, log, "latest_saved", string(id), func(header checkpointHeader, raw []byte) error {
		if header.ConversationID != id || header.CoveredGeneration > through || (best != nil && !checkpointNewer(header, bestHeader)) {
			return nil
		}
		cp, err := decodeCheckpoint(raw)
		if err != nil {
			return err
		}
		best, bestHeader = &cp, header
		return nil
	})
	if err != nil {
		return nil, err
	}
	return best, nil
}

func (s *Store) selectContextCheckpoint(ctx context.Context, current seam.ConversationCoordinate, generation int, operationID seam.OpaqueID) (*seam.ContextCheckpoint, error) {
	var best *seam.ContextCheckpoint
	var bestHeader checkpointHeader
	var candidateErr error
	var errHeader checkpointHeader
	err := scanCheckpointHistory(ctx, s.homes, s.log, "select", string(current.ConversationID), func(header checkpointHeader, raw []byte) error {
		if header.ConversationID != current.ConversationID || header.CoveredGeneration > generation ||
			(best != nil && !checkpointNewer(header, bestHeader)) {
			return nil
		}
		cp, err := decodeCheckpoint(raw)
		if err != nil {
			return err
		}
		if cp.CoveredGeneration == current.Generation && cp.CoveredHeadID != current.HeadID {
			return nil
		}
		compat := contextsummary.Read(cp.Method, cp.Summary)
		if !compat.Usable() {
			s.logCheckpointCompatibility(cp, compat)
			return nil
		}
		if cp.WorkingOperationID != "" && cp.WorkingOperationID != operationID {
			committed, checkErr := checkpointOperationCommitted(ctx, cp.WorkingOperationID)
			if checkErr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if candidateErr == nil || checkpointNewer(header, errHeader) {
					candidateErr, errHeader = checkErr, header
				}
				return nil
			}
			if !committed {
				return nil
			}
		}
		best, bestHeader = &cp, header
		return nil
	})
	if err != nil {
		return nil, err
	}
	if candidateErr != nil && (best == nil || checkpointNewer(errHeader, bestHeader)) {
		return nil, candidateErr
	}
	if best != nil {
		compat := contextsummary.Read(best.Method, best.Summary)
		if compat.Status == contextsummary.LegacyNarrative {
			s.logCheckpointCompatibility(*best, compat)
		}
	}
	return best, nil
}

// checkpointExists reads a stable prefix. Save rechecks the writer epoch under
// the append gate before using this answer to commit.
func checkpointExists(ctx context.Context, l *homes.Homes, log *slog.Logger, desired seam.ContextCheckpoint, desiredJSON []byte) (bool, error) {
	found := false
	err := scanCheckpointHistory(ctx, l, log, "lookup_id", string(desired.ID), func(header checkpointHeader, raw []byte) error {
		if header.ID != desired.ID {
			return nil
		}
		cp, err := decodeCheckpoint(raw)
		if err != nil {
			return err
		}
		stored, err := json.Marshal(cp)
		if err != nil {
			return fmt.Errorf("conversation: re-encode context checkpoint identity: %w", err)
		}
		if !bytes.Equal(stored, desiredJSON) {
			return admissionConflict("context_checkpoint_id", "The checkpoint identity is already used for different saved context.")
		}
		found = true
		return nil
	})
	return found, err
}
