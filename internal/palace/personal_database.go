package palace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const personalDatabaseDescription = "Standing agent personal Palace database"

func personalDatabaseName(agent seam.OpaqueID) string {
	return seam.AgentPersonalDatabaseName(agent)
}

func personalDatabaseCommand(agent seam.OpaqueID) string {
	sum := sha256.Sum256([]byte(agent))
	return "personal-db-first-use-v1-" + hex.EncodeToString(sum[:])
}

// EnsurePersonalDatabase implements the accepted standing-agent default.
// CreateDatabase remains the sole catalog writer; its principal-scoped stable
// command receipt serializes and replays concurrent first-use requests.
func (s *Store) EnsurePersonalDatabase(ctx context.Context, agent seam.OpaqueID) (seam.PalacePersonalDatabase, error) {
	name := personalDatabaseName(agent)
	out := seam.PalacePersonalDatabase{Database: name}
	if s == nil {
		return out, personalDatabaseError(seam.CodeRouteUnavailable, seam.PhaseRouting, "personal_database_store_unavailable")
	}
	if agent == "" {
		return out, personalDatabaseError(seam.CodeProtocolUnqualified, seam.PhaseValidation, "personal_database_identity_missing")
	}
	if ctx == nil {
		return out, personalDatabaseError(seam.CodeProtocolUnqualified, seam.PhaseValidation, "personal_database_writer_mismatch")
	}
	if err := memoryContext(ctx); err != nil {
		return out, err
	}
	writer, ok := seam.WriterFrom(ctx)
	if !ok || writer.Principal != string(agent) || writer.OperationID == "" {
		return out, personalDatabaseError(seam.CodeProtocolUnqualified, seam.PhaseValidation, "personal_database_writer_mismatch")
	}

	s.mu.Lock()
	_, exists := s.catalog[name]
	if exists {
		_, err := s.readExistingEngineLocked(name)
		s.mu.Unlock()
		if err != nil {
			s.personalDatabaseLog(name, "unavailable", "existing_snapshot_invalid")
			return out, personalDatabaseError(seam.CodeRouteUnavailable, seam.PhaseRouting, "personal_database_existing_unavailable")
		}
		s.personalDatabaseLog(name, "existing", "catalog_entry_verified")
		return out, nil
	}
	s.mu.Unlock()

	receipt, err := s.CreateDatabase(ctx, seam.PalaceDatabaseCreate{
		CommandID: personalDatabaseCommand(agent), Name: name, Description: personalDatabaseDescription,
	})
	if err == nil {
		out.Created = !receipt.Replayed
		outcome := "created"
		if receipt.Replayed {
			outcome = "existing"
		}
		s.personalDatabaseLog(name, outcome, "catalog_receipt")
		return out, nil
	}
	// A separately admitted catalog create may win between the existence read
	// and this call. Reuse only the exact deterministic target after verifying
	// its snapshot; all other conflicts and damaged storage remain errors.
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type == "database_exists" {
		s.mu.Lock()
		_, exists = s.catalog[name]
		if exists {
			_, verifyErr := s.readExistingEngineLocked(name)
			s.mu.Unlock()
			if verifyErr == nil {
				s.personalDatabaseLog(name, "existing", "concurrent_catalog_create")
				return out, nil
			}
			err = personalDatabaseError(seam.CodeRouteUnavailable, seam.PhaseRouting, "personal_database_existing_unavailable")
		} else {
			s.mu.Unlock()
		}
	}
	s.personalDatabaseLog(name, "failed", fmt.Sprintf("%T", err))
	return out, err
}

func personalDatabaseError(code seam.Code, phase seam.Phase, cause string) error {
	refusal := seam.RefusalDependencyUnavailable
	if code == seam.CodeProtocolUnqualified {
		refusal = seam.RefusalMalformedRequest
	}
	return databaseCreateError(code, phase, refusal, "The standing agent personal Palace database is unavailable.", cause)
}

func (s *Store) personalDatabaseLog(name, outcome, cause string) {
	if s == nil || s.log == nil {
		return
	}
	args := []any{"module", "palace", "operation", "personal_database_ensure",
		"database", name, "outcome", outcome, "cause", cause}
	if outcome == "failed" || outcome == "unavailable" {
		s.log.Warn("palace personal database ensure failed", args...)
		return
	}
	s.log.Info("palace personal database ensured", args...)
}

var _ seam.PalacePersonalDatabaseService = (*Store)(nil)
