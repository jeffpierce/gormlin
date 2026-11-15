package runartifacts

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) validateResource(ctx context.Context, caller seam.RunArtifactCaller, item seam.RunArtifactResourceInput) error {
	if item.ResourceID == "" {
		return artifactError("resource_identity", "A retained resource requires its exact source identity.")
	}
	switch item.Kind {
	case "job_output":
		job, err := s.jobs.Get(ctx, seam.JobTarget{JobID: item.ResourceID, JobAttemptID: item.AttemptID})
		if err != nil {
			return artifactError("resource_unavailable", "The exact command output resource is unavailable.")
		}
		origin := job.Producer
		if origin.Upstream == nil || origin.Upstream.RunID != caller.RunID {
			return artifactError("resource_scope", "The command output resource is outside this accepted run.")
		}
		if job.Output == nil {
			return artifactError("resource_not_retained", "The command has no retained output capture.")
		}
	case "dag_log_export":
		rows, err := s.sources.LogExports(ctx, string(caller.PrincipalID), caller.RunID)
		found := false
		for _, row := range rows {
			if row.CommandID == string(item.ResourceID) || row.ReceiptID == string(item.ResourceID) {
				found = true
			}
		}
		if !found {
			_ = err // An incomplete index cannot establish an absent source.
			return artifactError("resource_scope", "The exact Jobs log export is unavailable for this run.")
		}
	case "transcript":
		if !s.mem.hasTranscriptExport(caller.PrincipalID, caller.RunID, item.ResourceID, item.AttemptID) {
			return artifactError("resource_not_retained", "The exact transcript version is not retained for this Jobs run.")
		}
	default:
		return artifactError("resource_kind", "The requested retained resource kind is unsupported.")
	}
	return nil
}
