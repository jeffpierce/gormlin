package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type ShellZoomRequest struct {
	Action string   `json:"action"`
	Level  *float64 `json:"level,omitempty"`
}

type ShellZoomReply struct {
	Action          string  `json:"action"`
	Outcome         string  `json:"outcome"`
	Level           float64 `json:"level"`
	DefaultLevel    float64 `json:"default_level"`
	Factor          float64 `json:"factor"`
	ProjectionEpoch string  `json:"projection_epoch"`
}

type ShellZoomHandler func(context.Context, ShellZoomRequest) (ShellZoomReply, error)

func decodeShellZoom(raw json.RawMessage) (ShellZoomRequest, error) {
	var request ShellZoomRequest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return request, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return request, fmt.Errorf("shell zoom payload must contain exactly one object")
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields) // The strict decoder above already checked shape.
	_, hasLevel := fields["level"]
	switch request.Action {
	case "observe", "in", "out", "reset":
		if hasLevel {
			return request, fmt.Errorf("level is valid only for restore")
		}
	case "restore":
		if request.Level == nil || math.IsNaN(*request.Level) || math.IsInf(*request.Level, 0) {
			return request, fmt.Errorf("restore requires a finite level")
		}
	default:
		return request, fmt.Errorf("unknown shell zoom action")
	}
	return request, nil
}

func (r *Router) routeShellZoom(env Envelope, deps Deps, log *slog.Logger) {
	request, err := decodeShellZoom(env.Payload)
	if err != nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "Invalid shell zoom request: "+err.Error(), log)
		return
	}
	if deps.ShellZoom == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Native app zoom is unavailable.", log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneCommand, env.CorrelationID, func(ctx context.Context) {
		log.Info("shell zoom requested", "action", request.Action, "source_context", "shell_app")
		observed, err := deps.ShellZoom(ctx, request)
		if err != nil {
			log.Warn("shell zoom failed", "action", request.Action, "cause", err)
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "Native app zoom failed: "+err.Error(), log)
			return
		}
		log.Info("shell zoom observed", "action", observed.Action, "outcome", observed.Outcome,
			"zoom_level", observed.Level, "default_zoom_level", observed.DefaultLevel, "factor", observed.Factor,
			"projection_epoch", observed.ProjectionEpoch, "source_context", "shell_app")
		kind, payload := Outbound(KindReply, SchemaShellZoom, env.CorrelationID, observed)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
