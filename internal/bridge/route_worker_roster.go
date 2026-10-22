package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	schemaTable[KindQuery][seam.WorkerRosterSchema] = struct{}{}
	schemaTable[KindCommand][seam.WorkerRosterSchema] = struct{}{}
	schemaTable[KindReply][seam.WorkerRosterSchema] = struct{}{}
}

func (r *Router) routeWorkerRoster(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Endpoint == nil || deps.Lanes == nil || (env.Kind == KindQuery && deps.WorkerRoster == nil) || (env.Kind == KindCommand && (deps.WorkerRosterStop == nil || deps.Authority == nil)) {
		log.Warn("worker roster route unavailable", "module", string(seam.ModuleBridge),
			"schema", env.SchemaVersion, "correlation_id", env.CorrelationID, "kind", env.Kind,
			"decision_point", "dependency_precondition", "endpoint_available", deps.Endpoint != nil,
			"endpoint_valid", deps.Endpoint != nil && validEndpoint(*deps.Endpoint), "lanes_available", deps.Lanes != nil,
			"reader_available", deps.WorkerRoster != nil, "stopper_available", deps.WorkerRosterStop != nil,
			"authority_available", deps.Authority != nil)
		r.replyError(env, seam.CodeRouteUnavailable, "Spawned worker roster is unavailable.", log)
		return
	}
	var req struct {
		Cursor               string        `json:"cursor"`
		Limit                int           `json:"limit"`
		ParentConversationID seam.OpaqueID `json:"parent_conversation_id"`
		Action               string        `json:"action"`
		WorkOriginID         seam.OpaqueID `json:"work_origin_id"`
		OperationID          seam.OpaqueID `json:"operation_id"`
	}
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if len(env.Payload) > 4096 || decoder.Decode(&req) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		r.replyError(env, seam.CodeProtocolUnqualified, "Malformed worker roster request.", log)
		return
	}
	principal := deps.Endpoint.PrincipalID
	if env.Kind == KindCommand {
		if principal == "" || req.Action != "stop" || req.WorkOriginID == "" || req.Cursor != "" || req.Limit != 0 || req.ParentConversationID != "" {
			r.replyError(env, seam.CodeProtocolUnqualified, "Worker stop requires action stop and one exact work_origin_id.", log)
			return
		}
		ok, rejection := deps.Lanes.SubmitRecovery(seam.LaneCancel, env.CorrelationID, func(ctx context.Context) {
			ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
			defer cancel()
			result, err := deps.WorkerRosterStop.StopChildForOperator(ctx, principal, req.WorkOriginID)
			if err != nil {
				r.replyError(env, typedCode(err, seam.CodeRouteUnavailable), "The child stop could not be settled; refresh its retained state before retrying.", log)
				return
			}
			if result.Disposition == "cancel_requested" {
				operation := seam.OpaqueID("")
				if result.Invocation != nil {
					operation = result.Invocation.Accepted.OperationID
				}
				if operation == "" || result.WorkStop == nil {
					r.replyError(env, seam.CodeProtocolUnqualified, "The child stop receipt has no exact retained operation.", log)
					return
				}
				outcome, cancelErr := deps.Authority.Cancel(ctx, operation)
				if cancelErr != nil {
					r.replyError(env, seam.CodeRouteUnavailable, "The exact accepted child operation could not be cancelled; refresh its retained state.", log)
					return
				}
				log.Info("worker roster stop routed", "decision_point", "message_authority_cancel",
					"work_origin_id", req.WorkOriginID, "target_operation_id", operation, "outcome", outcome)
				kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, struct {
					Disposition   string                        `json:"disposition"`
					OperationID   seam.OpaqueID                 `json:"operation_id,omitempty"`
					WorkStop      *seam.WorkOperatorStopReceipt `json:"work_stop,omitempty"`
					CancelOutcome seam.CancelOutcome            `json:"cancel_outcome"`
				}{"cancel_requested", operation, result.WorkStop, outcome})
				r.post(kind, payload, env.CorrelationID)
				return
			}
			kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, result)
			r.post(kind, payload, env.CorrelationID)
		})
		if !ok {
			r.replyRejection(env, rejection, log)
		}
		return
	}
	if req.Action != "" || req.WorkOriginID != "" || req.OperationID != "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "Worker roster reads accept only parent conversation, cursor and limit.", log)
		return
	}
	if req.Limit == 0 {
		req.Limit = 30
	}
	if principal == "" || req.Limit < 1 || req.Limit > 50 {
		r.replyError(env, seam.CodeProtocolUnqualified, "Worker roster page size must be 1..50 and the host principal must be available.", log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		started := time.Now()
		page, err := deps.WorkerRoster.ReadWorkerRoster(ctx, principal, req.ParentConversationID, req.Cursor, req.Limit)
		if err != nil {
			log.Warn("worker roster read failed", workerRosterReadFailureAttrs(env, principal,
				req.ParentConversationID, req.Cursor, req.Limit, err, time.Since(started))...)
			r.replyError(env, seam.CodeRouteUnavailable, "Spawned worker roster could not be read.", log)
			return
		}
		log.Debug("worker roster read completed", "module", string(seam.ModuleBridge),
			"schema", env.SchemaVersion, "correlation_id", env.CorrelationID, "principal_id", principal,
			"parent_conversation_id", req.ParentConversationID, "cursor_present", req.Cursor != "",
			"cursor_bytes", len(req.Cursor), "limit", req.Limit, "rows", len(page.Rows),
			"next_cursor_present", page.NextCursor != "", "duration_ms", time.Since(started).Milliseconds())
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, page)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func workerRosterReadFailureAttrs(env Envelope, principal, parentConversationID seam.OpaqueID, cursor string, limit int, err error, elapsed time.Duration) []any {
	attrs := []any{"module", string(seam.ModuleBridge), "schema", env.SchemaVersion,
		"correlation_id", env.CorrelationID, "principal_id", principal,
		"parent_conversation_id", parentConversationID, "cursor_present", cursor != "",
		"cursor_bytes", len(cursor), "limit", limit, "duration_ms", elapsed.Milliseconds(),
		"error_type", fmt.Sprintf("%T", err)}
	var value seam.TypedError
	var pointer *seam.TypedError
	if errors.As(err, &value) {
		return append(attrs, "code", value.Code, "cause_source", value.UnderlyingCause.Source,
			"cause_type", value.UnderlyingCause.Type, "cause", boundedRosterCause(value.UnderlyingCause.Message))
	}
	if errors.As(err, &pointer) && pointer != nil {
		return append(attrs, "code", pointer.Code, "cause_source", pointer.UnderlyingCause.Source,
			"cause_type", pointer.UnderlyingCause.Type, "cause", boundedRosterCause(pointer.UnderlyingCause.Message))
	}
	var dbErr interface {
		error
		Code() int
	}
	if errors.As(err, &dbErr) && fmt.Sprintf("%T", dbErr) == "*sqlite.Error" {
		return append(attrs, "cause_type", "sqlite_error", "cause_code", dbErr.Code(),
			"cause", safeRosterErrorText(dbErr.Error()))
	}
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		return append(attrs, "cause_type", "json_syntax_error", "json_offset", syntax.Offset)
	}
	var mismatch *json.UnmarshalTypeError
	if errors.As(err, &mismatch) {
		return append(attrs, "cause_type", "json_type_mismatch", "json_field", mismatch.Field,
			"json_offset", mismatch.Offset, "expected_type", mismatch.Type.String())
	}
	// ReadWorkerRoster's remaining *errors.errorString paths are reviewed
	// static/storage failures. JSON decode failures above stay structural so
	// malformed retained bodies never enter logs.
	if fmt.Sprintf("%T", err) == "*errors.errorString" {
		return append(attrs, "cause_type", "error_string", "cause", safeRosterErrorText(err.Error()))
	}
	return append(attrs, "cause_type", "unclassified")
}

var (
	rosterSecretAssignment = regexp.MustCompile(`(?i)\b((?:[A-Za-z_]*(?:API_KEY|TOKEN|SECRET|PASSWORD|CREDENTIAL|AUTHORIZATION|COOKIE)[A-Za-z_]*)\s*[:=]\s*)[^\s,;]+`)
	rosterBearerToken      = regexp.MustCompile(`(?i)\b(Bearer\s+)[A-Za-z0-9._~+/-]{8,}`)
	rosterAPIKey           = regexp.MustCompile(`\b(?:sk-(?:ant-|proj-)?|AIza)[A-Za-z0-9_-]{10,}`)
	rosterCommonToken      = regexp.MustCompile(`\b(?:ghp_|github_pat_|xox[baprs]-|AKIA)[A-Za-z0-9_-]{12,}`)
)

func safeRosterErrorText(cause string) string {
	cause = rosterSecretAssignment.ReplaceAllString(cause, "${1}[REDACTED]")
	cause = rosterBearerToken.ReplaceAllString(cause, "${1}[REDACTED]")
	cause = rosterAPIKey.ReplaceAllString(cause, "[REDACTED]")
	cause = rosterCommonToken.ReplaceAllString(cause, "[REDACTED]")
	return boundedRosterCause(cause)
}

func boundedRosterCause(cause string) string {
	runes := []rune(strings.TrimSpace(cause))
	if len(runes) > 240 {
		return string(runes[:240]) + "…"
	}
	return string(runes)
}
