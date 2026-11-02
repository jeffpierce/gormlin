package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RouteCodexInstall handles the host-owned install/read/cancel lifecycle. Root
// composes the service and registers this route with RouterDeps and lanes.
func (r *Router) RouteCodexInstall(ctx context.Context, env Envelope, installer seam.CodexInstaller, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	request, ok := decodeCodexInstall(env.Payload)
	if !ok {
		r.replyErrorCause(env, seam.CodeProtocolUnqualified,
			"Codex installation takes only an action and the host-issued command ID for cancellation.",
			seam.RefusalMalformedRequest, log)
		return
	}
	if request.Action != seam.CodexInstallActionInstall && request.Action != seam.CodexInstallActionRead && request.Action != seam.CodexInstallActionCancel {
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, "Codex installation received an unknown action.",
			seam.RefusalUnknownAction, log)
		return
	}
	if !validCodexInstallKind(env.Kind, request) {
		r.replyErrorCause(env, seam.CodeProtocolUnqualified,
			"Codex installation uses commands for install/cancel and a query for read.",
			seam.RefusalMalformedRequest, log)
		return
	}
	if installer == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable, "Codex installation is not available on this host.",
			seam.RefusalCapabilityNotWired, log)
		return
	}
	var observation seam.CodexInstallObservation
	var err error
	switch request.Action {
	case seam.CodexInstallActionInstall:
		observation, err = installer.Install(ctx)
	case seam.CodexInstallActionRead:
		observation, err = installer.Read(ctx)
	case seam.CodexInstallActionCancel:
		observation, err = installer.Cancel(ctx, request.CommandID)
	default:
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, "Codex installation received an unknown action.",
			seam.RefusalUnknownAction, log)
		return
	}
	if err != nil {
		r.replyCodexInstallError(env, err, log)
		return
	}
	log.Info("bridge: codex install observation", "command_id", observation.CommandID,
		"state", observation.State, "cause_type", observation.CauseType,
		"exit_code", observation.ExitCode, "codex_found", observation.CodexFound,
		"codex_path", observation.CodexPath)
	kind, payload := OutboundWire(KindReply, seam.CodexInstallSchema, env.CorrelationID, observation)
	r.post(kind, payload, env.CorrelationID)
}

func decodeCodexInstall(raw []byte) (seam.CodexInstallRequest, bool) {
	var request seam.CodexInstallRequest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil {
		return request, false
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return request, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return request, false
	}
	if request.Action != seam.CodexInstallActionCancel {
		if _, supplied := fields["command_id"]; supplied {
			return request, false
		}
	}
	return request, request.Action != ""
}

func validCodexInstallKind(kind Kind, request seam.CodexInstallRequest) bool {
	switch request.Action {
	case seam.CodexInstallActionInstall:
		return kind == KindCommand && request.CommandID == ""
	case seam.CodexInstallActionRead:
		return kind == KindQuery && request.CommandID == ""
	case seam.CodexInstallActionCancel:
		return kind == KindCommand && request.CommandID != ""
	default:
		return false
	}
}

func (r *Router) replyCodexInstallError(env Envelope, err error, log *slog.Logger) {
	var installErr seam.CodexInstallError
	if errors.As(err, &installErr) {
		switch installErr.Cause {
		case seam.CodexInstallCauseCancelled:
			r.replyErrorCause(env, seam.CodeCancelled, "The Codex install action was cancelled before it was accepted.", seam.RefusalCancelled, log)
		case seam.CodexInstallCauseMissingCommandID:
			r.replyErrorCause(env, seam.CodeProtocolUnqualified, "Codex install cancellation requires its host-issued command ID.", seam.RefusalMissingCoordinates, log)
		case seam.CodexInstallCauseUnknownOperation:
			r.replyErrorCause(env, seam.CodeProtocolUnqualified, "That Codex install operation is no longer active on this host.", seam.RefusalTargetNotFound, log)
		case seam.CodexInstallCauseHostClosed:
			r.replyErrorCause(env, seam.CodeRouteUnavailable, "Codex installation stopped because this host is closing.", seam.RefusalHostClosed, log)
		default:
			r.replyErrorCause(env, seam.CodeRouteUnavailable, "Codex installation could not serve this action.", seam.RefusalInternalError, log)
		}
		return
	}
	r.replyErrorCause(env, seam.CodeRouteUnavailable, "Codex installation could not serve this action.", seam.RefusalInternalError, log)
}
