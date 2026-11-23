package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaStorage = seam.SchemaStorage

// sweeperNotRunning is what Admin shows while no cleanup service is composed.
const sweeperNotRunning = "Storage cleanup is not running in this build yet."

func init() {
	for _, kind := range []Kind{KindQuery, KindCommand, KindReply} {
		schemaTable[kind][SchemaStorage] = struct{}{}
	}
}

// routeStorage serves Admin > Storage: "read" and "sizes" queries, "save" and
// "sweep" commands. Saving takes no expected revision (the last save wins). Sizes
// and sweeping can take a while, so they run on their own goroutine behind no key
// and never hold the command lane. With no sweeper installed both answer plainly
// that cleanup is not running; the settings still read and save.
func (r *Router) routeStorage(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Storage == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Storage settings are unavailable.", log)
		return
	}
	var request seam.StorageRequest
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		r.replyError(env, seam.CodeProtocolUnqualified, "Storage needs a read, save, sizes or sweep action.", log)
		return
	}
	write := request.Action == seam.StorageActionSave || request.Action == seam.StorageActionSweep
	switch request.Action {
	case seam.StorageActionRead, seam.StorageActionSave, seam.StorageActionSizes, seam.StorageActionSweep:
	default:
		r.replyError(env, seam.CodeProtocolUnqualified, "Storage needs a read, save, sizes or sweep action.", log)
		return
	}
	if env.Kind == KindQuery && write || env.Kind == KindCommand && !write || request.Action == seam.StorageActionSave && request.Settings == nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "The storage action does not match its request kind.", log)
		return
	}
	job := func(ctx context.Context) { r.storageJob(ctx, env, deps, log, request) }
	var accepted bool
	var rejection *seam.Rejection
	switch request.Action {
	case seam.StorageActionSizes, seam.StorageActionSweep:
		accepted, rejection = deps.Lanes.SubmitRecoveryRequest(seam.LaneDiagnostic, env, job)
	case seam.StorageActionSave:
		accepted, rejection = deps.Lanes.SubmitRequest(seam.LaneCommand, env, job)
	default:
		accepted, rejection = deps.Lanes.SubmitRequest(seam.LaneDiagnostic, env, job)
	}
	if !accepted {
		r.replyRejection(env, rejection, log)
	}
}

func (r *Router) storageJob(ctx context.Context, env Envelope, deps Deps, log *slog.Logger, request seam.StorageRequest) {
	start := time.Now()
	fail := func(what string, err error) {
		log.Warn("bridge: storage request failed", "module", "bridge", "action", string(request.Action), "correlation_id", env.CorrelationID,
			"step", what, "cause", err.Error(), "elapsed_ms", time.Since(start).Milliseconds())
		r.replyTypedError(env, err, seam.CodeConfigInvalid, err.Error(), log)
	}
	reply := seam.StorageReply{Action: request.Action, Defaults: deps.Storage.DefaultStorageSettings(), Changed: []string{}, Problems: []seam.StorageFieldProblem{},
		SweeperRunning: deps.StorageSweeper != nil}
	if request.Action == seam.StorageActionSave {
		saved, changed, problems, err := deps.Storage.SaveStorageSettings(ctx, *request.Settings)
		if err != nil {
			fail("save", err)
			return
		}
		reply.Settings, reply.Changed, reply.Saved = saved, changed, len(problems) == 0
		if len(problems) > 0 {
			reply.Problems = problems
			reply.Message = "Nothing was saved. Fix the fields marked below."
			log.Info("bridge: storage settings refused", "module", "bridge", "correlation_id", env.CorrelationID, "fields", len(problems), "first", problems[0].Field)
		} else if len(changed) == 0 {
			reply.Message = "Already saved; nothing changed."
		} else {
			reply.Message = "Saved. The next cleanup pass uses these numbers."
		}
	} else {
		current, err := deps.Storage.ReadStorageSettings(ctx)
		if err != nil {
			fail("read settings", err)
			return
		}
		reply.Settings = current
	}
	switch request.Action {
	case seam.StorageActionSizes:
		if deps.StorageSweeper == nil {
			reply.Message = sweeperNotRunning
			log.Info("bridge: storage sizes not measured", "module", "bridge", "correlation_id", env.CorrelationID, "cause", "no storage sweeper is composed")
		} else {
			sizes, err := deps.StorageSweeper.Sizes(ctx)
			if err != nil {
				fail("sizes", err)
				return
			}
			reply.Sizes = &sizes
		}
	case seam.StorageActionSweep:
		log.Info("bridge: storage sweep requested", "module", "bridge", "correlation_id", env.CorrelationID, "sweeper_installed", deps.StorageSweeper != nil)
		if deps.StorageSweeper == nil {
			reply.Message = sweeperNotRunning
			log.Info("bridge: storage sweep not run", "module", "bridge", "correlation_id", env.CorrelationID, "cause", "no storage sweeper is composed")
		} else {
			sweep, err := deps.StorageSweeper.SweepNow(ctx)
			if err != nil {
				fail("sweep", err)
				return
			}
			reply.Sweep, reply.Message = &sweep, sweep.Message
			log.Info("bridge: storage sweep answered", "module", "bridge", "correlation_id", env.CorrelationID, "archived", sweep.Archived, "deleted", sweep.Deleted,
				"failed", sweep.Failed, "bytes_before", sweep.BytesBefore, "bytes_after", sweep.BytesAfter, "elapsed_ms", time.Since(start).Milliseconds())
		}
	}
	kind, payload := OutboundWire(KindReply, SchemaStorage, env.CorrelationID, reply)
	r.post(kind, payload, env.CorrelationID)
}
