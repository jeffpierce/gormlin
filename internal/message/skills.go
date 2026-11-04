package message

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// A catalog is captured once for this dispatch, including all model/tool rounds.
// A later file or directory setting edit affects the next accepted operation.
// Broken skills are diagnosed individually and never prevent ordinary chat.
func (a *Authority) captureSkillContext(ctx context.Context, job *dispatchJob) context.Context {
	if a.readSkillCatalog == nil {
		return ctx
	}
	catalog, err := a.readSkillCatalog(ctx, job.op.configRevision)
	if err != nil {
		if ctx.Err() == nil {
			a.log.Warn("message: skill catalog unavailable", "effect", "this turn runs without the skill catalog", "module", "message",
				"operation_id", job.op.operationID, "config_revision", job.op.configRevision.String(),
				"cause_type", fmt.Sprintf("%T", err))
		}
		return ctx
	}
	job.skills = seam.CloneSkillCatalog(catalog)
	execution := tools.ExecutionContextFrom(ctx)
	execution.Skills = job.skills
	ctx = tools.WithExecutionContext(ctx, execution)
	if job.skills != nil {
		a.log.Info("message: skill catalog captured", "module", "message",
			"operation_id", job.op.operationID, "config_revision", job.op.configRevision.String(),
			"catalog_digest", job.skills.Digest, "skill_count", len(job.skills.Skills),
			"diagnostic_count", len(job.skills.Diagnostics))
		for _, diagnostic := range job.skills.Diagnostics {
			a.log.Debug("message: skill source diagnostic", "module", "message",
				"operation_id", job.op.operationID, "catalog_digest", job.skills.Digest,
				"path", diagnostic.Path, "cause", diagnostic.Code)
		}
	}
	return ctx
}
