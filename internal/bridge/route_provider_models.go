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

const (
	SchemaProviderModelsRead    = "gormlin.provider.models.read.v1"
	SchemaProviderModelsRefresh = "gormlin.provider.models.refresh.v1"
)

type providerModelsRequest struct {
	Binding          seam.BindingCoordinate `json:"binding"`
	ExpectedRevision uint64                 `json:"expected_revision"`
}

type providerModelsReply struct {
	SchemaVersion string                      `json:"schema_version"`
	Snapshot      modeldiscovery.Snapshot     `json:"snapshot"`
	Refresh       *modeldiscovery.Observation `json:"refresh,omitempty"`
}

func init() {
	schemaTable[KindQuery][SchemaProviderModelsRead] = struct{}{}
	schemaTable[KindCommand][SchemaProviderModelsRefresh] = struct{}{}
	schemaTable[KindReply][SchemaProviderModelsRead] = struct{}{}
	schemaTable[KindReply][SchemaProviderModelsRefresh] = struct{}{}
}

func (r *Router) routeProviderModels(env Envelope, deps Deps, log *slog.Logger) {
	if (env.SchemaVersion == SchemaProviderModelsRead && env.Kind != KindQuery) ||
		(env.SchemaVersion == SchemaProviderModelsRefresh && env.Kind != KindCommand) {
		r.replyError(env, CodeBridgeUnknownSchema, "Model discovery schema does not accept this message kind.", log)
		return
	}
	if deps.ModelDiscovery == nil || deps.Lanes == nil || deps.Endpoint == nil ||
		deps.Endpoint.EndpointID == "" || deps.Endpoint.PrincipalID == "" || deps.Endpoint.Generation < 1 {
		r.replyError(env, seam.CodeRouteUnavailable, "Model discovery is unavailable for this host endpoint.", log)
		return
	}
	request, valid := decodeProviderModels(env)
	if !valid {
		r.replyError(env, seam.CodeProtocolUnqualified, "Model discovery requires a bounded exact binding and a positive revision for refresh.", log)
		return
	}
	job := func(ctx context.Context) {
		started := time.Now()
		reply, err := providerModelsExecute(ctx, env.SchemaVersion, request, deps.ModelDiscovery)
		if err != nil {
			code, message := providerModelsError(err)
			log.Warn("model discovery bridge request unavailable", "code", code,
				"schema", env.SchemaVersion, "elapsed_ms", time.Since(started).Milliseconds())
			r.replyError(env, code, message, log)
			return
		}
		// Inventory travels once in LastSuccess; attempt receipts carry metadata.
		// No partial/truncated inventory is published.
		encoded, err := json.Marshal(reply)
		if err != nil || len(encoded) > modeldiscovery.MaxPayloadBytes+(128<<10) {
			r.replyError(env, seam.CodeRouteUnavailable, "Model discovery reply could not be delivered. Read its saved inventory; delivery failure does not establish no observation.", log)
			return
		}
		kind, body := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, body, env.CorrelationID)
		var attemptID, successID string
		var inventoryCount int
		if reply.Refresh != nil {
			attemptID = string(reply.Refresh.ID)
		} else if reply.Snapshot.LatestAttempt != nil {
			attemptID = string(reply.Snapshot.LatestAttempt.ID)
		}
		if reply.Snapshot.LastSuccess != nil {
			successID = string(reply.Snapshot.LastSuccess.ID)
			inventoryCount = len(reply.Snapshot.LastSuccess.Models)
		}
		log.Info("model discovery bridge reply", "schema", env.SchemaVersion, "bytes", len(encoded),
			"current", reply.Snapshot.Current, "stale", reply.Snapshot.Stale,
			"attempt_id", attemptID, "inventory_id", successID, "inventory_count", inventoryCount,
			"elapsed_ms", time.Since(started).Milliseconds())
	}
	var ok bool
	var rejection *seam.Rejection
	if env.SchemaVersion == SchemaProviderModelsRefresh {
		// Tracked, bounded round trips do not block ordinary command drainers or
		// consume cancel/diagnostic capacity. No untracked goroutines are created.
		ok, rejection = deps.Lanes.SubmitRecovery(seam.LaneCommand, env.CorrelationID, job)
	} else {
		ok, rejection = deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, job)
	}
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func providerModelsExecute(ctx context.Context, schema string, request providerModelsRequest, discovery ModelDiscovery) (providerModelsReply, error) {
	reply := providerModelsReply{SchemaVersion: schema}
	var refreshErr error
	if schema == SchemaProviderModelsRefresh {
		// Coordinator owns its 30-second provider deadline and bounded local
		// persistence after cancellation. Readback receives a separate five seconds.
		refreshCtx, cancel := context.WithTimeout(ctx, modeldiscovery.RefreshTimeout+modeldiscovery.PersistenceTimeout)
		observation, err := discovery.Refresh(refreshCtx, request.ExpectedRevision, request.Binding)
		cancel()
		if observation.ID == "" {
			if err == nil {
				err = &modeldiscovery.Error{Cause: "observation_unavailable"}
			}
			return reply, err
		}
		reply.Refresh, refreshErr = &observation, err
	}
	readCtx, cancelRead := context.WithTimeout(ctx, 5*time.Second)
	defer cancelRead()
	snapshot, err := discovery.Read(readCtx, request.Binding)
	if err != nil {
		return reply, &modeldiscovery.Error{Cause: "read_failed"}
	}
	reply.Snapshot = snapshot
	if reply.Refresh != nil && snapshot.LatestAttempt != nil && snapshot.LatestAttempt.ID == reply.Refresh.ID {
		reply.Refresh = snapshot.LatestAttempt
	}
	var failure *modeldiscovery.Error
	if errors.As(refreshErr, &failure) && failure.Cause == "persistence_failed" {
		// A returned terminal result is not necessarily a durable receipt when
		// persistence failed. Only the matching ledger observation may replace it.
		if snapshot.LatestAttempt == nil || snapshot.LatestAttempt.ID != reply.Refresh.ID {
			return reply, refreshErr
		}
		reply.Refresh = snapshot.LatestAttempt
	}
	if reply.Snapshot.LatestAttempt != nil {
		metadata := *reply.Snapshot.LatestAttempt
		metadata.Models = nil
		reply.Snapshot.LatestAttempt = &metadata
	}
	if reply.Refresh != nil {
		metadata := *reply.Refresh
		metadata.Models = nil
		reply.Refresh = &metadata
	}
	return reply, nil
}

func decodeProviderModels(env Envelope) (providerModelsRequest, bool) {
	var request providerModelsRequest
	if len(env.Payload) > 4096 {
		return request, false
	}
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return request, false
	}
	b := request.Binding
	for _, value := range []string{string(b.ModelBindingID), string(b.AccountID), string(b.RouteInstanceID), string(b.RouteTypeID), b.VendorModelID} {
		if len(value) > 256 || !utf8.ValidString(value) || strings.TrimSpace(value) == "" || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return request, false
		}
	}
	return request, b.RouteGeneration > 0 && b.ExecutionMode.Valid() &&
		(env.SchemaVersion != SchemaProviderModelsRefresh || request.ExpectedRevision > 0)
}

func providerModelsError(err error) (seam.Code, string) {
	var typed *modeldiscovery.Error
	if errors.As(err, &typed) {
		switch typed.Cause {
		case "route_busy", "refresh_capacity":
			return seam.CodeAdmissionQueueFull, "Model discovery is already active for this route or at capacity. Read saved state, then retry."
		case "invalid_binding":
			return seam.CodeProtocolUnqualified, "Model discovery requires an exact binding and current configuration revision."
		case "persistence_failed":
			return seam.CodeRouteUnavailable, "The discovery observation could not be confirmed durable. Read saved inventory before another refresh."
		}
	}
	return seam.CodeRouteUnavailable, "Model discovery state could not be read. Read saved inventory before another refresh."
}
