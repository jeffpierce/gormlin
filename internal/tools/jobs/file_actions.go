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
	case "archive", "unarchive", "delete", "archived", "archived_review":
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
		if contextual, ok := files.(interface {
			DeleteContext(context.Context, string, string) error
		}); ok {
			err = contextual.DeleteContext(ctx, string(p.JobID), by)
		} else {
			err = files.Delete(string(p.JobID), by)
		}
	case "archived":
		principal, principalErr := archivedReadPrincipal(ctx)
		reader, ok := files.(interface {
			ListArchivedPage(context.Context, seam.OpaqueID, seam.ArchivedJobPageRequest) (seam.ArchivedJobPage, error)
		})
		if principalErr != nil {
			return tools.ToolResult{}, principalErr
		}
		if !ok {
			return tools.ToolResult{}, &Error{CodeUnavailable, "Qualified archive discovery is unavailable."}
		}
		page, readErr := reader.ListArchivedPage(ctx, principal, seam.ArchivedJobPageRequest{Cursor: p.listCursor, Limit: value(p.Limit)})
		if readErr != nil {
			return tools.ToolResult{}, &Error{CodeUnavailable, readErr.Error()}
		}
		return tools.JSONResult(page)
	case "archived_review":
		principal, principalErr := archivedReadPrincipal(ctx)
		if principalErr != nil {
			return tools.ToolResult{}, principalErr
		}
		reader, ok := files.(interface {
			ReadArchivedChildReview(context.Context, seam.OpaqueID, string) (seam.ArchivedChildReviewReply, error)
		})
		if !ok {
			return tools.ToolResult{}, &Error{CodeUnavailable, "Archived child review is unavailable for this operation."}
		}
		result, readErr := reader.ReadArchivedChildReview(ctx, principal, string(p.JobID))
		if readErr != nil {
			return tools.ToolResult{}, &Error{CodeUnavailable, readErr.Error()}
		}
		return tools.JSONResult(result)
	}
	if err != nil {
		return tools.ToolResult{}, &Error{seam.CodeJobInvalid, err.Error()}
	}
	return tools.JSONResult(map[string]string{"job_id": string(p.JobID), "action": p.Action, "result": "done"})
}

func archivedReadPrincipal(ctx context.Context) (seam.OpaqueID, error) {
	exec := tools.ExecutionContextFrom(ctx)
	if exec.AcceptedOrigin == nil {
		return "", &Error{CodeOriginMissing, "An accepted operation principal is required for archive discovery."}
	}
	principal := exec.AcceptedOrigin.Endpoint.PrincipalID
	if work := exec.AcceptedOrigin.Work; work != nil {
		if principal != "" && work.Producer.PrincipalID != principal {
			return "", &Error{CodeOriginMissing, "The accepted principal is inconsistent."}
		}
		principal = work.Producer.PrincipalID
	}
	if principal == "" {
		return "", &Error{CodeOriginMissing, "The accepted operation principal is unavailable."}
	}
	return principal, nil
}
