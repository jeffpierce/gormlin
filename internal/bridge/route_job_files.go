package bridge

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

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
	SchemaJobsArchive   = "gormlin.jobs.archive.v1"
	SchemaJobsUnarchive = "gormlin.jobs.unarchive.v1"
	SchemaJobsDelete    = "gormlin.jobs.delete.v1"
	SchemaJobsArchived  = "gormlin.jobs.archived.v1"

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
}

func (r *Router) routeJobFiles(env Envelope, deps Deps, log *slog.Logger) {
	if deps.JobFiles == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Job archive and delete are unavailable.", log)
		return
	}
	lane := seam.LaneCommand
	if env.SchemaVersion == SchemaJobsArchived {
		lane = seam.LaneDiagnostic
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(context.Context) {
		start := time.Now()
		body, err := jobFilesRequest(env, deps.JobFiles, log)
		if err != nil {
			logRefusalContext(log, "bridge: job file request refused", err, seam.CodeJobInvalid, "module", "bridge", "schema", env.SchemaVersion, "correlation_id", env.CorrelationID, "cause", err.Error())
			r.replyTypedError(env, err, seam.CodeJobInvalid, err.Error(), log)
			return
		}
		log.Info("bridge: job file request done", "module", "bridge", "schema", env.SchemaVersion, "correlation_id", env.CorrelationID, "elapsed_ms", time.Since(start).Milliseconds())
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func jobFilesRequest(env Envelope, files JobFileLifecycle, log *slog.Logger) (any, error) {
	if env.SchemaVersion == SchemaJobsArchived {
		return files.ListArchived()
	}
	var q struct {
		JobID string `json:"job_id"`
	}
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
		err = files.Delete(q.JobID, jobFileActor)
	}
	if err != nil {
		return nil, err
	}
	return struct {
		JobID string `json:"job_id"`
	}{q.JobID}, nil
}
