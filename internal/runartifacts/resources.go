package runartifacts

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) validateResourceTx(ctx context.Context, tx *ledger.WriteTx, caller seam.RunArtifactCaller, item seam.RunArtifactResourceInput) error {
	if item.ResourceID == "" {
		return artifactError("resource_identity", "A retained resource requires its exact source identity.")
	}
	switch item.Kind {
	case "job_output":
		var principal, producer string
		err := tx.QueryRow(ctx, `SELECT principal_id,producer_json FROM command_jobs WHERE job_id=? AND job_attempt_id=?`, string(item.ResourceID), string(item.AttemptID)).Scan(&principal, &producer)
		if err != nil {
			return artifactError("resource_unavailable", "The exact command output resource is unavailable.")
		}
		var origin seam.JobProducer
		if json.Unmarshal([]byte(producer), &origin) != nil || principal != string(caller.PrincipalID) || origin.PrincipalID != caller.PrincipalID || origin.Upstream == nil || origin.Upstream.RunID != caller.RunID {
			return artifactError("resource_scope", "The command output resource is outside this accepted run.")
		}
		var exists int
		if err = tx.QueryRow(ctx, `SELECT 1 FROM command_job_output_captures WHERE job_id=? AND job_attempt_id=?`, string(item.ResourceID), string(item.AttemptID)).Scan(&exists); err != nil {
			if err == sql.ErrNoRows {
				return artifactError("resource_not_retained", "The command has no retained output capture.")
			}
			return err
		}
	case "dag_log_export":
		var found int
		err := tx.QueryRow(ctx, `SELECT 1 FROM dag_log_exports WHERE principal_id=? AND run_id=? AND (command_id=? OR receipt_id=?)`, string(caller.PrincipalID), string(caller.RunID), string(item.ResourceID), string(item.ResourceID)).Scan(&found)
		if err != nil {
			return artifactError("resource_scope", "The exact Jobs log export is unavailable for this run.")
		}
	case "transcript":
		var found int
		err := tx.QueryRow(ctx, `SELECT 1 FROM run_artifact_evidence_exports WHERE principal_id=? AND run_id=? AND resource_kind='transcript' AND resource_id=? AND attempt_id=?`,
			string(caller.PrincipalID), string(caller.RunID), string(item.ResourceID), string(item.AttemptID)).Scan(&found)
		if err != nil {
			return artifactError("resource_not_retained", "The exact transcript version is not retained for this Jobs run.")
		}
	default:
		return artifactError("resource_kind", "The requested retained resource kind is unsupported.")
	}
	return nil
}
