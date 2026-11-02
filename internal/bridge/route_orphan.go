package bridge

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaOrphanInspect       = seam.SchemaOrphanInspect
	SchemaOrphanRelease       = seam.SchemaOrphanRelease
	SchemaNativeOrphanAbandon = seam.SchemaNativeOrphanAbandon
)

func init() {
	schemaTable[KindQuery][SchemaOrphanInspect] = struct{}{}
	schemaTable[KindCommand][SchemaOrphanRelease] = struct{}{}
	schemaTable[KindCommand][SchemaNativeOrphanAbandon] = struct{}{}
	for _, schema := range []string{SchemaOrphanInspect, SchemaOrphanRelease, SchemaNativeOrphanAbandon} {
		schemaTable[KindReply][schema] = struct{}{}
	}
}

func (r *Router) routeOrphan(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Orphans == nil || deps.Endpoint == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Owner recovery is unavailable.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		body, err := orphanRequest(ctx, env, deps)
		if err != nil {
			logRefusalContext(log, "conversation owner recovery refused", err, seam.CodeOrphanHeld, "schema", env.SchemaVersion, "code", typedCode(err, seam.CodeOrphanHeld))
			r.replyTypedError(env, err, seam.CodeOrphanHeld, err.Error(), log)
			return
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func orphanRequest(ctx context.Context, env Envelope, deps Deps) (any, error) {
	if env.SchemaVersion == SchemaOrphanInspect {
		var request seam.OrphanInspectRequest
		if err := json.Unmarshal(env.Payload, &request); err != nil {
			return nil, err
		}
		request.Endpoint = *deps.Endpoint
		return deps.Orphans.InspectOrphan(ctx, request)
	}
	var command seam.OrphanReleaseCommand
	if err := json.Unmarshal(env.Payload, &command); err != nil {
		return nil, err
	}
	command.Endpoint = *deps.Endpoint
	if env.SchemaVersion == SchemaNativeOrphanAbandon {
		native, ok := deps.Orphans.(seam.NativeOrphanRecovery)
		if !ok {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Native orphan abandonment is unavailable."}
		}
		// The retained native context (authority, credential source) stays in the
		// host; the page receives only the abandonment receipt.
		reply, err := native.AbandonNativeOrphan(ctx, command)
		if err != nil {
			return nil, err
		}
		return reply.OrphanReleaseReply, nil
	}
	return deps.Orphans.ReleaseOrphan(ctx, command)
}
