package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// JobFileLifecycle is the one authority that archives, unarchives and deletes
// job files and makes every in-process copy agree (internal/joblifecycle).
type JobFileLifecycle interface {
	Archive(id, by string) error
	Unarchive(id, by string) error
	Delete(id, by string) error
	ListArchived() (joblifecycle.ArchivedPage, error)
}

const (
	SchemaJobsArchive             = seam.SchemaJobsArchive
	SchemaJobsUnarchive           = seam.SchemaJobsUnarchive
	SchemaJobsDelete              = seam.SchemaJobsDelete
	SchemaJobsArchived            = seam.SchemaJobsArchived
	SchemaJobsArchivedPage        = seam.SchemaJobsArchivedPage
	SchemaJobsArchivedChildReview = seam.SchemaJobsArchivedChildReview

	// jobFileActor is the "by" the bridge passes: these commands come from the operator.
	jobFileActor = "operator"
)

func init() {
	for _, schema := range []string{SchemaJobsArchive, SchemaJobsUnarchive, SchemaJobsDelete} {
		schemaTable[KindCommand][schema] = struct{}{}
		schemaTable[KindReply][schema] = struct{}{}
	}
	schemaTable[KindQuery][SchemaJobsArchived] = struct{}{}
	schemaTable[KindReply][SchemaJobsArchived] = struct{}{}
	schemaTable[KindQuery][SchemaJobsArchivedPage] = struct{}{}
	schemaTable[KindReply][SchemaJobsArchivedPage] = struct{}{}
	schemaTable[KindQuery][SchemaJobsArchivedChildReview] = struct{}{}
	schemaTable[KindReply][SchemaJobsArchivedChildReview] = struct{}{}
}

func (r *Router) routeJobFiles(env Envelope, deps Deps, log *slog.Logger) {
	if deps.JobFiles == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Job archive and delete are unavailable.", log)
		return
	}
	lane := seam.LaneCommand
	if env.SchemaVersion == SchemaJobsArchived || env.SchemaVersion == SchemaJobsArchivedPage || env.SchemaVersion == SchemaJobsArchivedChildReview {
		lane = seam.LaneDiagnostic
	}
	ok, rejection := deps.Lanes.SubmitRequest(lane, env, func(ctx context.Context) {
		start := time.Now()
		var principal seam.OpaqueID
		if deps.Endpoint != nil {
			principal = deps.Endpoint.PrincipalID
		}
		body, err := jobFilesRequestForPrincipal(ctx, env, deps.JobFiles, log, principal)
		if err != nil {
			logRefusalContext(log, "bridge: job file request refused", err, seam.CodeJobInvalid, "module", "bridge", "schema", env.SchemaVersion, "correlation_id", env.CorrelationID, "cause", err.Error())
			r.replyTypedError(env, err, seam.CodeJobInvalid, err.Error(), log)
			return
		}
		log.Info("bridge: job file request done", "module", "bridge", "schema", env.SchemaVersion, "correlation_id", env.CorrelationID, "elapsed_ms", time.Since(start).Milliseconds())
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func jobFilesRequest(env Envelope, files JobFileLifecycle, log *slog.Logger) (any, error) {
	return jobFilesRequestContext(context.Background(), env, files, log)
}

func jobFilesRequestContext(ctx context.Context, env Envelope, files JobFileLifecycle, log *slog.Logger) (any, error) {
	return jobFilesRequestForPrincipal(ctx, env, files, log, "")
}

func jobFilesRequestForPrincipal(ctx context.Context, env Envelope, files JobFileLifecycle, log *slog.Logger, principal seam.OpaqueID) (any, error) {
	if env.SchemaVersion == SchemaJobsArchived || env.SchemaVersion == SchemaJobsArchivedPage {
		if principal == "" {
			return nil, seam.TypedError{Code: seam.CodeJobInvalid, Message: "An exact operator principal is required to read the archive."}
		}
		reader, ok := files.(interface {
			ListArchivedPage(context.Context, seam.OpaqueID, seam.ArchivedJobPageRequest) (seam.ArchivedJobPage, error)
		})
		if !ok {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Qualified archive discovery is unavailable."}
		}
		var q seam.ArchivedJobPageRequest
		if json.Unmarshal(env.Payload, &q) != nil {
			return nil, seam.TypedError{Code: seam.CodeJobInvalid, Message: "The archive page request is invalid."}
		}
		page, err := reader.ListArchivedPage(ctx, principal, q)
		if errors.Is(err, jobfiles.ErrArchiveChanged) {
			restartingCursor := q.Cursor != ""
			log.Info("archive changed during page read; restarting at top", "module", "bridge", "receipt", true, "cause", err.Error())
			q.Cursor = ""
			page, err = reader.ListArchivedPage(ctx, principal, q)
			if errors.Is(err, jobfiles.ErrArchiveChanged) {
				log.Info("archive changed during restart", "module", "bridge", "receipt", true, "cause", err.Error())
				return nil, seam.TypedError{Code: seam.CodeGenerationStale, CauseType: seam.RefusalGenerationStale, Message: "The archive changed. Refresh it to see what remains."}
			}
			if err == nil && restartingCursor {
				page.CursorReset = true
			}
		}
		if err != nil {
			return nil, err
		}
		if env.SchemaVersion == SchemaJobsArchived && !page.TotalExact {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Some archive records cannot be attributed or ordered. Use the current archive view to review the incomplete list."}
		}
		return page, nil
	}
	if env.SchemaVersion == SchemaJobsArchivedChildReview {
		var q seam.JobFileRequest
		var fields map[string]json.RawMessage
		if json.Unmarshal(env.Payload, &fields) != nil || len(fields) != 1 || fields["job_id"] == nil || json.Unmarshal(env.Payload, &q) != nil || q.JobID == "" || principal == "" {
			return nil, seam.TypedError{Code: seam.CodeJobInvalid, Message: "An exact archived child job and operator are required."}
		}
		reader, ok := files.(interface {
			ReadArchivedChildReview(context.Context, seam.OpaqueID, string) (seam.ArchivedChildReviewReply, error)
		})
		if !ok {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Archived child review is unavailable."}
		}
		return reader.ReadArchivedChildReview(ctx, principal, q.JobID)
	}
	var q seam.JobFileRequest
	if err := json.Unmarshal(env.Payload, &q); err != nil || q.JobID == "" {
		return nil, seam.TypedError{Code: seam.CodeJobInvalid, Message: "A job id is required."}
	}
	var err error
	switch env.SchemaVersion {
	case SchemaJobsArchive:
		err = files.Archive(q.JobID, jobFileActor)
	case SchemaJobsUnarchive:
		err = files.Unarchive(q.JobID, jobFileActor)
	case SchemaJobsDelete:
		if q.ArchiveMonth != "" {
			scoped, ok := files.(interface {
				DeleteInArchiveMonth(context.Context, string, string, string) error
			})
			if !ok {
				return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Deleting archived jobs by month is unavailable."}
			}
			err = scoped.DeleteInArchiveMonth(ctx, q.JobID, jobFileActor, q.ArchiveMonth)
		} else if contextual, ok := files.(interface {
			DeleteContext(context.Context, string, string) error
		}); ok {
			err = contextual.DeleteContext(ctx, q.JobID, jobFileActor)
		} else {
			err = files.Delete(q.JobID, jobFileActor)
		}
	}
	if err != nil {
		return nil, err
	}
	return seam.JobFileReceipt{JobID: q.JobID}, nil
}
