package jobs

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// FileLifecycle archives, unarchives and deletes job files of every kind
// (internal/joblifecycle).
type FileLifecycle interface {
	Archive(id, by string) error
	Unarchive(id, by string) error
	Delete(id, by string) error
	ListArchived() (joblifecycle.ArchivedPage, error)
}

func isFileAction(action string) bool {
	switch action {
	case "archive", "unarchive", "delete", "archived":
		return true
	}
	return false
}

// fileAction runs one lifecycle action as the calling agent. The refusal cause
// from the jobs home reaches the agent verbatim.
func fileAction(ctx context.Context, files FileLifecycle, p params) (tools.ToolResult, error) {
	if files == nil {
		return tools.ToolResult{}, &Error{CodeUnavailable, "job archive and delete are unavailable"}
	}
	by := string(tools.ExecutionContextFrom(ctx).StandingAgentID)
	if by == "" {
		return tools.ToolResult{}, &Error{CodeOriginMissing, "the calling agent id is unavailable"}
	}
	slog.DebugContext(ctx, "jobs tool file action", "module", "jobs", "action", p.Action, "job_id", p.JobID, "by", by)
	var err error
	switch p.Action {
	case "archive":
		err = files.Archive(string(p.JobID), by)
	case "unarchive":
		err = files.Unarchive(string(p.JobID), by)
	case "delete":
		err = files.Delete(string(p.JobID), by)
	case "archived":
		page, lerr := files.ListArchived()
		if lerr != nil {
			return tools.ToolResult{}, &Error{CodeUnavailable, lerr.Error()}
		}
		return tools.JSONResult(page)
	}
	if err != nil {
		return tools.ToolResult{}, &Error{seam.CodeJobInvalid, err.Error()}
	}
	return tools.JSONResult(map[string]string{"job_id": string(p.JobID), "action": p.Action, "result": "done"})
}
