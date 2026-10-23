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
	SchemaPricingRefresh     = "gormlin.pricing.refresh.v1"
	SchemaPricingRecalculate = "gormlin.pricing.recalculate.v1"
	pricingReadLimit         = 16 << 20
)

type pricingReadRequest struct {
	Action     string        `json:"action"`
	VendorID   string        `json:"vendor_id,omitempty"`
	SnapshotID seam.OpaqueID `json:"snapshot_id,omitempty"`
	EstimateID seam.OpaqueID `json:"estimate_id,omitempty"`
	Limit      int           `json:"limit,omitempty"`
	Cursor     string        `json:"cursor,omitempty"`
}

type pricingRecalculateRequest struct {
	EstimateID seam.OpaqueID `json:"estimate_id"`
	SnapshotID seam.OpaqueID `json:"snapshot_id"`
}

func init() {
	schemaTable[KindQuery][seam.SchemaPricingStatus] = struct{}{}
	schemaTable[KindQuery][seam.SchemaPricingRead] = struct{}{}
	schemaTable[KindReply][seam.SchemaPricingStatus] = struct{}{}
	schemaTable[KindReply][seam.SchemaPricingRead] = struct{}{}
	schemaTable[KindCommand][SchemaPricingRefresh] = struct{}{}
	schemaTable[KindReply][SchemaPricingRefresh] = struct{}{}
	schemaTable[KindCommand][SchemaPricingRecalculate] = struct{}{}
	schemaTable[KindReply][SchemaPricingRecalculate] = struct{}{}
}

func (r *Router) routePricing(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Pricing == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Published pricing is unavailable on this host.", log)
		return
	}
	if env.SchemaVersion == seam.SchemaPricingStatus {
		if env.Kind != KindQuery {
			r.replyError(env, CodeBridgeUnknownSchema, "Pricing status accepts query messages only.", log)
			return
		}
		r.runPricingRead(env, deps, log, func(ctx context.Context) (any, error) { return deps.Pricing.Status(ctx) })
		return
	}
	if env.SchemaVersion == SchemaPricingRefresh {
		if env.Kind != KindCommand {
			r.replyError(env, CodeBridgeUnknownSchema, "Pricing refresh accepts command messages only.", log)
			return
		}
		var request struct {
			VendorID string `json:"vendor_id"`
		}
		if !decodePricing(env.Payload, &request) || !pricingVendor(request.VendorID) {
			r.replyError(env, seam.CodeProtocolUnqualified, "Pricing refresh requires vendor_id openai, anthropic, gemini or ollama.", log)
			return
		}
		r.runPricingCommand(env, deps, log, func(ctx context.Context) (any, error) { return deps.Pricing.Refresh(ctx, request.VendorID) })
		return
	}
	if env.SchemaVersion == SchemaPricingRecalculate {
		if env.Kind != KindCommand {
			r.replyError(env, CodeBridgeUnknownSchema, "Pricing recalculation accepts command messages only.", log)
			return
		}
		var request pricingRecalculateRequest
		if !decodePricing(env.Payload, &request) || request.EstimateID == "" || request.SnapshotID == "" {
			r.replyError(env, seam.CodeProtocolUnqualified, "Pricing recalculation requires an exact retained estimate and snapshot ID.", log)
			return
		}
		r.runPricingCommand(env, deps, log, func(ctx context.Context) (any, error) {
			return deps.Pricing.Recalculate(ctx, request.EstimateID, request.SnapshotID)
		})
		return
	}
	if env.Kind != KindQuery {
		r.replyError(env, CodeBridgeUnknownSchema, "Pricing inspection accepts query messages only.", log)
		return
	}
	var request pricingReadRequest
	if !decodePricing(env.Payload, &request) {
		r.replyError(env, seam.CodeProtocolUnqualified, "Malformed pricing inspection request.", log)
		return
	}
	switch request.Action {
	case "snapshots":
		if !pricingVendor(request.VendorID) || request.Limit < 0 || request.Limit > 100 || len(request.Cursor) > 2048 {
			r.replyError(env, seam.CodeProtocolUnqualified, "Snapshot history requires a supported vendor, a page size up to 100, and a bounded cursor.", log)
			return
		}
		reader, ok := deps.Pricing.(seam.PricingSnapshotMetadataReader)
		if !ok {
			r.replyError(env, seam.CodeRouteUnavailable, "Paged pricing snapshot metadata is unavailable on this host.", log)
			return
		}
		r.runPricingRead(env, deps, log, func(ctx context.Context) (any, error) {
			return reader.SnapshotMetadata(ctx, seam.PricingSnapshotMetadataQuery{
				VendorID: request.VendorID, Limit: request.Limit, Cursor: request.Cursor,
			})
		})
	case "snapshot":
		if request.SnapshotID == "" {
			r.replyError(env, seam.CodeProtocolUnqualified, "Snapshot inspection requires an exact snapshot ID.", log)
			return
		}
		r.runPricingRead(env, deps, log, func(ctx context.Context) (any, error) { return deps.Pricing.Snapshot(ctx, request.SnapshotID) })
	case "estimate":
		if request.EstimateID == "" {
			r.replyError(env, seam.CodeProtocolUnqualified, "Estimate inspection requires an exact retained estimate ID.", log)
			return
		}
		r.runPricingRead(env, deps, log, func(ctx context.Context) (any, error) { return deps.Pricing.EstimateByID(ctx, request.EstimateID) })
	default:
		r.replyError(env, seam.CodeProtocolUnqualified, "Pricing inspection action must be status, snapshots, snapshot, or estimate.", log)
	}
}

func (r *Router) runPricingRead(env Envelope, deps Deps, log *slog.Logger, read func(context.Context) (any, error)) {
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		result, err := read(ctx)
		if err != nil {
			if errors.Is(err, seam.ErrPricingMetadataCursor) {
				r.replyError(env, seam.CodeProtocolUnqualified, "Pricing snapshot cursor is invalid for this vendor. Reload the snapshot history.", log)
				return
			}
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "Published pricing could not be read.", log)
			return
		}
		r.postPricing(env, result, log)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func (r *Router) runPricingCommand(env Envelope, deps Deps, log *slog.Logger, run func(context.Context) (any, error)) {
	ok, rejection := deps.Lanes.SubmitRecovery(seam.LaneCommand, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		result, err := run(ctx)
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "Published pricing operation could not be completed.", log)
			return
		}
		r.postPricing(env, result, log)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func (r *Router) postPricing(env Envelope, result any, log *slog.Logger) {
	encoded, err := json.Marshal(result)
	if err != nil || len(encoded) > pricingReadLimit {
		r.replyError(env, seam.CodeRouteUnavailable, "Published pricing result exceeded the bridge delivery limit.", log)
		return
	}
	kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, result)
	r.post(kind, payload, env.CorrelationID)
}

func decodePricing(raw json.RawMessage, target any) bool {
	if len(raw) == 0 || len(raw) > 8192 {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target) == nil && decoder.Decode(&struct{}{}) == io.EOF
}

func pricingVendor(value string) bool {
	return value == "openai" || value == "anthropic" || value == "gemini" || value == "ollama"
}
