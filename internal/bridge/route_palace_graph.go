package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaPalaceGraphQuery = seam.SchemaPalaceGraphQuery

func init() {
	schemaTable[KindQuery][SchemaPalaceGraphQuery] = struct{}{}
	schemaTable[KindReply][SchemaPalaceGraphQuery] = struct{}{}
}

func decodePalaceGraph(raw []byte, query *seam.PalaceGraphQuery) error {
	if len(raw) > 16<<10 {
		return errors.New("Palace graph query exceeds the allowed size")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(query); err != nil {
		return errors.New("Palace graph query fields are invalid")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("Palace graph query contains trailing JSON")
	}
	if strings.TrimSpace(query.Database) == "" || query.Database != strings.TrimSpace(query.Database) {
		return errors.New("Palace graph query requires an explicit database")
	}
	if query.MemoryID <= 0 {
		return errors.New("Palace graph query requires a positive memory_id")
	}
	if query.Direction == "" {
		query.Direction = "both"
	}
	if query.Direction != "outgoing" && query.Direction != "incoming" && query.Direction != "both" {
		return errors.New("Palace graph query direction must be outgoing, incoming, or both")
	}
	if query.Offset < 0 {
		return errors.New("Palace graph query offset cannot be negative")
	}
	if query.Limit == 0 {
		query.Limit = 25
	}
	if query.Limit < 0 || query.Limit > 100 {
		return errors.New("Palace graph query limit must be between 1 and 100")
	}
	return nil
}

func (r *Router) routePalaceGraph(env Envelope, deps Deps, log *slog.Logger) {
	// This boundary's OWN two refusals classify themselves, mirroring
	// route_palace_crosslink.go:191-203. replyError derives cause_type from the code
	// alone, and ERR-ROUTE-UNAVAILABLE covers many refusals at this layer
	// (refusal_cause_map.go:12-17), so it reached the page unclassified — the gap
	// docs/claude-code-palace-2f-result-2026-09-22.md records against these two
	// lines. Neither refusal has a host error to read: a nil dependency is this
	// composition's state and a decode failure is this decoder's own verdict, so the
	// route is the producer and says which one it is.
	if deps.PalaceGraph == nil || deps.Lanes == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable, "Palace relationships are unavailable.",
			seam.RefusalCapabilityNotWired, log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		var query seam.PalaceGraphQuery
		if err := decodePalaceGraph(env.Payload, &query); err != nil {
			r.replyErrorCause(env, seam.CodeProtocolUnqualified, err.Error(),
				seam.RefusalMalformedRequest, log)
			return
		}
		page, err := deps.PalaceGraph.QueryGraph(ctx, query)
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		log.Info("bridge: Palace graph completed", "database", page.Database, "root_id", page.Memory.ID,
			"direction", page.Direction, "offset", page.Offset, "limit", page.Limit, "total", page.Total)
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, page)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
