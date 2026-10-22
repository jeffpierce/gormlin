package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaPalaceIndexStart   = "gormlin.palace.index.start.v1"
	SchemaPalaceIndexStatus  = "gormlin.palace.index.status.v1"
	SchemaPalaceIndexControl = "gormlin.palace.index.control.v1"
	// SchemaPalaceIndexCoverage is contracts/catalog/palace-index-coverage.v1.md's
	// one wire verb. It is registered for KindQuery and KindReply and DELIBERATELY
	// not for KindCommand: "Bridge query gormlin.palace.index.coverage.v1 is a
	// query, never a command", so a command-kind envelope carrying it is refused
	// by the allowlist before any route sees it.
	SchemaPalaceIndexCoverage = "gormlin.palace.index.coverage.v1"
)

func init() {
	schemaTable[KindCommand][SchemaPalaceIndexStart] = struct{}{}
	schemaTable[KindReply][SchemaPalaceIndexStart] = struct{}{}
	schemaTable[KindQuery][SchemaPalaceIndexStatus] = struct{}{}
	schemaTable[KindReply][SchemaPalaceIndexStatus] = struct{}{}
	schemaTable[KindCommand][SchemaPalaceIndexControl] = struct{}{}
	schemaTable[KindReply][SchemaPalaceIndexControl] = struct{}{}
	schemaTable[KindQuery][SchemaPalaceIndexCoverage] = struct{}{}
	schemaTable[KindReply][SchemaPalaceIndexCoverage] = struct{}{}
}

func decodePalaceIndex(raw []byte, target any) error {
	if len(raw) > 64<<10 {
		return errors.New("Palace index request exceeds the allowed size.")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("Palace index request fields are invalid.")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("Palace index request contains trailing JSON.")
	}
	return nil
}

func (r *Router) routePalaceIndex(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceIndex == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Memory Bank index maintenance is unavailable.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		var body any
		var err error
		switch env.SchemaVersion {
		case SchemaPalaceIndexStart:
			var request seam.PalaceIndexStart
			err = decodePalaceIndex(env.Payload, &request)
			if err == nil {
				body, err = deps.PalaceIndex.StartIndex(ctx, request)
			}
		case SchemaPalaceIndexStatus:
			var query seam.PalaceIndexQuery
			err = decodePalaceIndex(env.Payload, &query)
			if err == nil {
				body, err = deps.PalaceIndex.ReadIndex(ctx, query)
			}
		case SchemaPalaceIndexControl:
			var control seam.PalaceIndexControl
			err = decodePalaceIndex(env.Payload, &control)
			if err == nil {
				body, err = deps.PalaceIndex.ControlIndex(ctx, control)
			}
		default:
			err = errors.New("unknown Palace index schema")
		}
		if err != nil {
			code := typedCode(err, seam.CodeProtocolUnqualified)
			log.Warn("bridge: Palace index refused", "schema", env.SchemaVersion, "code", code)
			r.replyError(env, code, err.Error(), log)
			return
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// routePalaceIndexCoverage is the transport edge for the coverage query. It is
// separate from routePalaceIndex on purpose: coverage is a different service with
// a different authority (a read-only projection that owns no bytes and starts no
// run), so an unwired index maintenance service must not make a coverage read
// unavailable, nor the reverse.
//
// It always rides the diagnostic lane, because there is no command form. A nil
// service refuses with ERR-ROUTE-UNAVAILABLE and never a zeroed report: "0
// embedded" and "could not read the database" are opposite facts
// (palace-index-coverage.v1.md, Failure). The 10-minute budget the other Palace
// index routes use is not copied — a coverage read is one bounded pass over one
// View with no embedding call in it, so it carries the shorter budget below and a
// hung read surfaces as a timeout instead of holding a diagnostic lane slot for
// ten minutes.
func (r *Router) routePalaceIndexCoverage(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceIndexCoverage == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Memory Bank index coverage is unavailable.", log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		var query seam.PalaceIndexCoverageQuery
		if err := decodePalaceIndex(env.Payload, &query); err != nil {
			log.Warn("bridge: Palace index coverage refused", "schema", env.SchemaVersion,
				"code", seam.CodeProtocolUnqualified)
			r.replyError(env, seam.CodeProtocolUnqualified, err.Error(), log)
			return
		}
		body, err := deps.PalaceIndexCoverage.ReadIndexCoverage(ctx, query)
		if err != nil {
			code := typedCode(err, seam.CodeProtocolUnqualified)
			log.Warn("bridge: Palace index coverage refused", "schema", env.SchemaVersion, "code", code)
			r.replyError(env, code, err.Error(), log)
			return
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
