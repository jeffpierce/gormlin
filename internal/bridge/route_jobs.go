package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaJobsList              = seam.SchemaJobsList
	SchemaJobsStatus            = seam.SchemaJobsStatus
	SchemaJobsOutput            = seam.SchemaJobsOutput
	SchemaJobsCancel            = seam.SchemaJobsCancel
	SchemaJobsHeldResults       = seam.SchemaJobsHeldResults
	SchemaJobsHeldResultResolve = seam.SchemaJobsHeldResultResolve
)

func init() {
	for _, schema := range []string{SchemaJobsList, SchemaJobsStatus, SchemaJobsOutput, seam.SchemaJobsActions, seam.SchemaJobsGoalChoices, SchemaJobsHeldResults} {
		schemaTable[KindQuery][schema] = struct{}{}
		schemaTable[KindReply][schema] = struct{}{}
	}
	schemaTable[KindCommand][SchemaJobsCancel] = struct{}{}
	schemaTable[KindReply][SchemaJobsCancel] = struct{}{}
	schemaTable[KindCommand][SchemaJobsHeldResultResolve] = struct{}{}
	schemaTable[KindReply][SchemaJobsHeldResultResolve] = struct{}{}
	schemaTable[KindCommand][seam.SchemaJobsResolveResources] = struct{}{}
	schemaTable[KindReply][seam.SchemaJobsResolveResources] = struct{}{}
	schemaTable[KindCommand][seam.SchemaJobsGoalTag] = struct{}{}
	schemaTable[KindReply][seam.SchemaJobsGoalTag] = struct{}{}
}

func (r *Router) routeJobs(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Jobs == nil || deps.Endpoint == nil {
		r.replyUnwired(env, "Command jobs are unavailable.", log)
		return
	}
	arrived := time.Now()
	lane := seam.LaneDiagnostic
	if env.SchemaVersion == SchemaJobsCancel || env.SchemaVersion == SchemaJobsHeldResultResolve || env.SchemaVersion == seam.SchemaJobsGoalTag || env.SchemaVersion == seam.SchemaJobsResolveResources {
		lane = seam.LaneCancel
	}
	log.Info("bridge: job route", "lane", lane)
	// No key: a job stop, goal tag or resource resolution runs at once on its own goroutine and
	// never queues behind another request (the store orders writes to one job itself), so a slow
	// stop of one job cannot delay the stop of another. Reads are on the diagnostic lane: also at once.
	ok, rejection := deps.Lanes.SubmitKeyedRequest(lane, "", env, func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		started := time.Now()
		body, err := jobsRequest(ctx, env, deps)
		measured := env.SchemaVersion == SchemaJobsList || env.SchemaVersion == SchemaJobsStatus || env.SchemaVersion == SchemaJobsHeldResults
		if err != nil {
			if measured {
				logJobsRead(log, env, arrived, started, 0, 0, "read_failed", err)
			}
			var unwired unwiredRouteOwner
			if errors.As(err, &unwired) {
				if measured {
					r.replyUnwiredMessage(env)
				} else {
					r.replyUnwired(env, string(unwired), log)
				}
				return
			}
			replyLog := log
			if env.SchemaVersion == SchemaJobsCancel {
				replyLog = log.With("owner", OwnerCommandJobs, "outcome", "refused", "elapsed_ms", time.Since(arrived).Milliseconds())
			}
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), replyLog)
			return
		}
		if measured {
			rows := 1
			switch page := body.(type) {
			case seam.JobList:
				rows = len(page.Jobs)
			case seam.HeldJobResultList:
				rows = len(page.Results)
			}
			r.replyJobsRead(env, log, arrived, started, env.SchemaVersion, body, rows, 0)
			return
		}
		if resolution, ok := body.(seam.HeldJobResultResolveReply); ok {
			log.Info("bridge: held job result resolved", "receipt", true, "owner", OwnerCommandJobs,
				"result_id", resolution.ResultID, "job_id", resolution.JobID, "choice", resolution.Choice,
				"actor", resolution.Actor, "disposition", resolution.Disposition,
				"duplicate_accepted", resolution.DuplicateAccepted)
		}
		if cancel, ok := body.(seam.JobCancelAdmission); ok {
			log.Info("bridge: job cancel served", "receipt", true, "owner", OwnerCommandJobs,
				"job_id", cancel.Job.JobID, "job_attempt_id", cancel.Job.JobAttemptID, "command_id", cancel.Action.Receipt.CommandID,
				"disposition", cancel.Disposition, "elapsed_ms", time.Since(arrived).Milliseconds())
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func jobsRequest(ctx context.Context, env Envelope, deps Deps) (any, error) {
	actor := seam.JobControlActor{Endpoint: *deps.Endpoint}
	decode := func(target any) error {
		if err := json.Unmarshal(env.Payload, target); err != nil {
			return seam.TypedError{Code: seam.CodeJobInvalid, Message: "Malformed command-job request."}
		}
		return nil
	}
	switch env.SchemaVersion {
	case SchemaJobsList:
		var q seam.JobsListRequest
		if err := decode(&q); err != nil {
			return nil, err
		}
		return deps.Jobs.List(ctx, actor, seam.JobListQuery{Limit: q.Limit, BeforeJobID: q.Cursor, State: q.State})
	case SchemaJobsHeldResults:
		var q seam.HeldJobResultsRequest
		if err := decode(&q); err != nil {
			return nil, err
		}
		controller, ok := deps.Jobs.(seam.HeldJobResultController)
		if !ok {
			return nil, unwiredRouteOwner("Held job result review is unavailable.")
		}
		return controller.ListHeldJobResults(ctx, actor)
	case SchemaJobsStatus:
		var q seam.JobTarget
		if err := decode(&q); err != nil {
			return nil, err
		}
		return deps.Jobs.Status(ctx, actor, q)
	case SchemaJobsOutput:
		var q seam.JobOutputQuery
		if err := decode(&q); err != nil {
			return nil, err
		}
		return deps.Jobs.Output(ctx, actor, q)
	case seam.SchemaJobsActions:
		var q seam.JobActionPageQuery
		if err := decode(&q); err != nil {
			return nil, err
		}
		reader, ok := deps.Jobs.(seam.JobActionPageReader)
		if !ok {
			return nil, unwiredRouteOwner("Command action history is unavailable.")
		}
		return reader.ActionsPage(ctx, actor, q)
	case seam.SchemaJobsGoalChoices:
		return goalChoices(ctx, deps)
	case seam.SchemaJobsGoalTag:
		var q seam.JobGoalTagRequest
		if err := decode(&q); err != nil {
			return nil, err
		}
		return operatorGoalTag(ctx, deps, q)
	case SchemaJobsHeldResultResolve:
		var request seam.HeldJobResultResolveRequest
		if err := decode(&request); err != nil {
			return nil, err
		}
		controller, ok := deps.Jobs.(seam.HeldJobResultController)
		if !ok {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Held job result review is unavailable."}
		}
		command := seam.HeldJobResultResolveCommand{ResultID: request.ResultID, Choice: request.Choice, Actor: "operator"}
		return controller.ResolveHeldJobResult(ctx, actor, command)
	case SchemaJobsCancel:
		var command seam.JobCancelCommand
		if err := decode(&command); err != nil {
			return nil, err
		}
		command.Actor = actor
		return deps.Jobs.Cancel(ctx, command)
	case seam.SchemaJobsResolveResources:
		var command seam.JobResolveResourcesCommand
		if err := decode(&command); err != nil {
			return nil, err
		}
		command.Actor = actor
		resolver, ok := deps.Jobs.(seam.OperatorJobResourceResolver)
		if !ok {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Resource resolution is unavailable."}
		}
		return resolver.ResolveResources(ctx, command)
	}
	return nil, seam.TypedError{Code: seam.CodeJobInvalid, Message: "Unsupported command-job request."}
}
