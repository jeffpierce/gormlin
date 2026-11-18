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
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const SourceModelsReadSchema = "gormlin.source-models.read.v1"

// SourceModelsReadRequest names a route, never a fabricated model binding.
type SourceModelsReadRequest struct {
	ConfigRevision uint64                         `json:"config_revision"`
	Route          modeldiscovery.RouteCoordinate `json:"route"`
}

// SourceModelsReadReply keeps the authority's exact retained evidence. Missing
// LastSuccess is explicitly unavailable, distinct from an observed empty list.
// ReadCause preserves a failed authority read alongside any returned evidence.
type SourceModelsReadReply struct {
	SchemaVersion     string                       `json:"schema_version"`
	Snapshot          modeldiscovery.RouteSnapshot `json:"snapshot"`
	InventoryObserved bool                         `json:"inventory_observed"`
	ReadCause         string                       `json:"read_cause,omitempty"`
}

func init() {
	schemaTable[KindQuery][SourceModelsReadSchema] = struct{}{}
	schemaTable[KindReply][SourceModelsReadSchema] = struct{}{}
}

func (r *Router) routeSourceModelsRead(env Envelope, deps Deps, log *slog.Logger) {
	if env.Kind != KindQuery {
		r.replyError(env, CodeBridgeUnknownSchema, "Retained model inventory accepts queries only.", log)
		return
	}
	var request SourceModelsReadRequest
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if len(env.Payload) > 4096 || decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF || !validSourceModelsRead(request) {
		r.replyError(env, seam.CodeProtocolUnqualified, "Retained inventory requires a positive config revision and exact route coordinate.", log)
		return
	}
	if deps.ModelDiscovery == nil || deps.Lanes == nil || deps.Endpoint == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Retained model inventory authority is unavailable.", log)
		return
	}
	ok, rejection := deps.Lanes.SubmitRequest(seam.LaneDiagnostic, env, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		snapshot, err := deps.ModelDiscovery.ReadRoute(ctx, request.ConfigRevision, request.Route)
		reply := SourceModelsReadReply{SchemaVersion: SourceModelsReadSchema, Snapshot: snapshot, InventoryObserved: snapshot.LastSuccess != nil}
		if err != nil {
			reply.ReadCause = "read_failed"
			var typed *modeldiscovery.Error
			if errors.As(err, &typed) {
				reply.ReadCause = typed.Cause
			} else if errors.Is(err, context.Canceled) {
				reply.ReadCause = "canceled"
			} else if errors.Is(err, context.DeadlineExceeded) {
				reply.ReadCause = "deadline_exceeded"
			}
		}
		// Send inventory once; retain latest attempt identity, timing and cause.
		if snapshot.LatestAttempt != nil {
			metadata := *snapshot.LatestAttempt
			metadata.Models = nil
			reply.Snapshot.LatestAttempt = &metadata
		}
		encoded, encodeErr := json.Marshal(reply)
		if encodeErr != nil || len(encoded) > modeldiscovery.MaxPayloadBytes+(128<<10) {
			r.replyError(env, seam.CodeRouteUnavailable, "Retained model inventory reply exceeds delivery limits or cannot be encoded.", log)
			return
		}
		log.DebugContext(ctx, "retained model inventory reply", "correlation_id", env.CorrelationID,
			"config_revision", request.ConfigRevision, "route_instance_id", request.Route.RouteInstanceID,
			"route_generation", request.Route.RouteGeneration, "inventory_observed", reply.InventoryObserved,
			"current", snapshot.Current, "stale", snapshot.Stale, "refreshing", snapshot.Refreshing, "read_cause", reply.ReadCause)
		kind, body := OutboundWire(KindReply, SourceModelsReadSchema, env.CorrelationID, reply)
		r.post(kind, body, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func validSourceModelsRead(request SourceModelsReadRequest) bool {
	route := request.Route
	for _, value := range []string{string(route.AccountID), string(route.RouteInstanceID), string(route.RouteTypeID), string(route.CredentialReference)} {
		if len(value) > 256 || !utf8.ValidString(value) || strings.TrimSpace(value) == "" || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return false
		}
	}
	return request.ConfigRevision > 0 && route.RouteGeneration > 0
}
