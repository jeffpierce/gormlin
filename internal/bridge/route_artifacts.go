package bridge

// route_artifacts.go -- the Artifacts surface: gormlin.artifacts.list/read/
// preview.v1 (queries) and gormlin.artifacts.open_external/reveal.v1
// (commands). list, read and preview run on the diagnostic lane, which admits
// each request at once on its own goroutine, so a slow preview (a cache miss
// in a PDF or Office engine) never queues behind or in front of another
// route. open_external and reveal launch software on this computer: they are
// operator actions that exist only here, on the page bridge. They are refused
// for a phone viewer, and no agent tool can reach them.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const artifactsMaxRequestBytes = 8 << 10

func init() {
	for _, schema := range []string{seam.SchemaArtifactsList, seam.SchemaArtifactsRead, seam.SchemaArtifactsPreview} {
		schemaTable[KindQuery][schema] = struct{}{}
		schemaTable[KindReply][schema] = struct{}{}
	}
	for _, schema := range []string{seam.SchemaArtifactsOpenExternal, seam.SchemaArtifactsReveal} {
		schemaTable[KindCommand][schema] = struct{}{}
		schemaTable[KindReply][schema] = struct{}{}
	}
}

func (r *Router) routeForArtifacts(schema string) routeHandler {
	switch schema {
	case seam.SchemaArtifactsList, seam.SchemaArtifactsRead, seam.SchemaArtifactsPreview,
		seam.SchemaArtifactsOpenExternal, seam.SchemaArtifactsReveal:
		return r.routeArtifacts
	}
	return nil
}

// decodeArtifactsRequest reads one strict JSON object within the size bound.
func decodeArtifactsRequest(raw []byte, into any) bool {
	if len(raw) > artifactsMaxRequestBytes {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(into) == nil && decoder.Decode(&struct{}{}) == io.EOF
}

func (r *Router) routeArtifacts(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Artifacts == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Artifacts are unavailable.", log)
		return
	}
	var job func(context.Context) any
	lane, recovery := seam.LaneDiagnostic, false
	switch env.SchemaVersion {
	case seam.SchemaArtifactsList:
		var q seam.ArtifactsListQuery
		if !decodeArtifactsRequest(env.Payload, &q) {
			r.replyError(env, seam.CodeProtocolUnqualified, "Malformed artifact list request.", log)
			return
		}
		job = func(ctx context.Context) any { return deps.Artifacts.List(ctx, q) }
	case seam.SchemaArtifactsRead:
		var q seam.ArtifactsReadQuery
		if !decodeArtifactsRequest(env.Payload, &q) {
			r.replyError(env, seam.CodeProtocolUnqualified, "Malformed artifact read request.", log)
			return
		}
		job = func(ctx context.Context) any { return deps.Artifacts.Read(ctx, q) }
	case seam.SchemaArtifactsPreview:
		var q seam.ArtifactsPreviewRequest
		if !decodeArtifactsRequest(env.Payload, &q) {
			r.replyError(env, seam.CodeProtocolUnqualified, "Malformed artifact preview request.", log)
			return
		}
		job = func(ctx context.Context) any { return deps.Artifacts.Preview(ctx, q) }
	case seam.SchemaArtifactsOpenExternal, seam.SchemaArtifactsReveal:
		if deps.SurfaceKind == "phone" {
			log.Info("artifacts: open refused for phone viewer", "receipt", true, "schema", env.SchemaVersion, "cause", "operator_action_on_host_only")
			r.replyError(env, seam.CodeRouteUnavailable, "Files open on the computer running Gormlin, not from a phone.", log)
			return
		}
		var c seam.ArtifactsOpenCommand
		if !decodeArtifactsRequest(env.Payload, &c) {
			r.replyError(env, seam.CodeProtocolUnqualified, "Malformed artifact open request.", log)
			return
		}
		lane, recovery = seam.LaneCommand, true
		if env.SchemaVersion == seam.SchemaArtifactsReveal {
			job = func(ctx context.Context) any { return deps.Artifacts.Reveal(ctx, c) }
		} else {
			job = func(ctx context.Context) any { return deps.Artifacts.OpenExternal(ctx, c) }
		}
	}
	run := func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		reply := job(ctx)
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	}
	var ok bool
	var rejection *seam.Rejection
	if recovery {
		ok, rejection = deps.Lanes.SubmitRecoveryRequest(lane, env, run)
	} else {
		ok, rejection = deps.Lanes.SubmitRequest(lane, env, run)
	}
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
