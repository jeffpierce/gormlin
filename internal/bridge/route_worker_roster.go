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
			"endpoint_valid", deps.Endpoint != nil, "lanes_available", deps.Lanes != nil,
			"reader_available", deps.WorkerRoster != nil, "stopper_available", deps.WorkerRosterStop != nil,
			"authority_available", deps.Authority != nil)
		r.replyError(env, seam.CodeRouteUnavailable, "Spawned worker roster is unavailable.", log)
		return
	}
	var req seam.WorkerRosterRequest
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if len(env.Payload) > 4096 || decoder.Decode(&req) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		r.replyError(env, seam.CodeProtocolUnqualified, "Malformed worker roster request.", log)
		return
	}
	principal := deps.Endpoint.PrincipalID
	if env.Kind == KindCommand {
		if req.Action != seam.WorkerRosterActionStop || req.WorkOriginID == "" || req.Cursor != "" || req.Limit != 0 || req.ParentConversationID != "" {
			r.replyError(env, seam.CodeProtocolUnqualified, "Worker stop requires action stop and one exact work_origin_id.", log)
			return
		}
		ok, rejection := deps.Lanes.SubmitRecoveryRequest(seam.LaneCancel, env, func(ctx context.Context) {
			ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
			defer cancel()
			result, err := deps.WorkerRosterStop.StopChildForOperator(ctx, principal, req.WorkOriginID)
			if err != nil {
				var pending *seam.WorkAdmissionUnsettledError
				if errors.As(err, &pending) && pending != nil {
					message := "The work admission outcome and Stop are unconfirmed. Refresh to inspect the worker's state."
					operation := string(pending.OperationID)
					if rosterOperationID.MatchString(operation) && safeRosterErrorText(operation) == operation {
						message = "The work admission outcome and Stop for operation " + operation + " are unconfirmed. Refresh to inspect the worker's state."
					}
					r.replyError(env, seam.CodeRouteUnavailable, message, log)
					return
				}
				_, cause := workerRosterFailureCause(err)
				if cause == "" {
					cause = "the retained worker state is unavailable"
				}
				r.replyError(env, typedCode(err, seam.CodeRouteUnavailable), "The child stop could not be settled: "+cause, log)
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
				kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, seam.WorkerRosterStopOutcome{
					Disposition: "cancel_requested", OperationID: operation, WorkStop: result.WorkStop, CancelOutcome: outcome})
				r.post(kind, payload, env.CorrelationID)
				return
			}
			kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, seam.WorkerRosterStopOutcome{Disposition: result.Disposition, WorkStop: result.WorkStop})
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
	if req.Limit < 1 || req.Limit > 50 {
		r.replyError(env, seam.CodeProtocolUnqualified, "Worker roster page size must be 1..50.", log)
		return
	}
	// A roster page is a state read, but the first one in a process reads every
	// retained job file. It runs beside the diagnostic drainer, so page reads
	// and UI receipts never queue behind it.
	ok, rejection := deps.Lanes.SubmitRecoveryRequest(seam.LaneDiagnostic, env, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		started := time.Now()
		page, err := deps.WorkerRoster.ReadWorkerRoster(ctx, principal, req.ParentConversationID, req.Cursor, req.Limit)
		if err != nil {
			attrs, cause := workerRosterReadFailureAttrs(env, principal,
				req.ParentConversationID, req.Cursor, req.Limit, err, time.Since(started))
			log.Warn("worker roster read failed", attrs...)
			// The reply carries the same cause the log names, so the Board's
			// "Child agents" line says why, not only that, the read failed.
			r.replyError(env, seam.CodeRouteUnavailable, "Spawned worker roster could not be read: "+cause, log)
			return
		}
		log.Debug("worker roster read completed", "module", string(seam.ModuleBridge),
			"schema", env.SchemaVersion, "correlation_id", env.CorrelationID, "principal_id", principal,
			"parent_conversation_id", req.ParentConversationID, "cursor_present", req.Cursor != "",
			"cursor_bytes", len(req.Cursor), "limit", req.Limit, "rows", len(page.Rows),
			"next_cursor_present", page.NextCursor != "", "duration_ms", time.Since(started).Milliseconds())
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, page)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// workerRosterReadFailureAttrs returns the warning's attributes and the cause
// text the reply carries. Every failure, whatever its type, leaves with a cause.
func workerRosterReadFailureAttrs(env Envelope, principal, parentConversationID seam.OpaqueID, cursor string, limit int, err error, elapsed time.Duration) ([]any, string) {
	attrs := []any{"module", string(seam.ModuleBridge), "schema", env.SchemaVersion,
		"correlation_id", env.CorrelationID, "principal_id", principal,
		"parent_conversation_id", parentConversationID, "cursor_present", cursor != "",
		"cursor_bytes", len(cursor), "limit", limit, "duration_ms", elapsed.Milliseconds(),
		"error_type", fmt.Sprintf("%T", err),
		"effect", "no roster page is returned; the caller shows this cause instead of fresh child agent rows"}
	classified, cause := workerRosterFailureCause(err)
	if cause == "" {
		cause = fmt.Sprintf("%T with no message", err)
	}
	return append(append(attrs, classified...), "cause", cause), cause
}

// workerRosterFailureCause names why a roster read failed. A typed error gives
// its operator-safe message. A JSON decode failure gives where it happened and
// a structural description, because the decoder's own text can quote retained
// bytes. Every other error gives its own text. All of it is redacted and bounded.
func workerRosterFailureCause(err error) ([]any, string) {
	var typed seam.TypedError
	var pointer *seam.TypedError
	found := errors.As(err, &typed)
	if !found && errors.As(err, &pointer) && pointer != nil {
		typed, found = *pointer, true
	}
	if found {
		text := typed.Message
		if text == "" {
			text = string(typed.Code)
		}
		if typed.UnderlyingCause.Message != "" {
			text += " (" + typed.UnderlyingCause.Message + ")"
		}
		return []any{"code", typed.Code, "cause_source", typed.UnderlyingCause.Source,
			"cause_type", typed.UnderlyingCause.Type}, rosterCauseInContext(err, typed, text)
	}
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		return []any{"cause_type", "json_syntax_error", "json_offset", syntax.Offset},
			rosterCauseInContext(err, syntax, fmt.Sprintf("the retained record is not valid JSON at byte %d", syntax.Offset))
	}
	var mismatch *json.UnmarshalTypeError
	if errors.As(err, &mismatch) {
		expected := "another type"
		if mismatch.Type != nil {
			expected = mismatch.Type.String()
		}
		return []any{"cause_type", "json_type_mismatch", "json_field", mismatch.Field,
				"json_offset", mismatch.Offset, "expected_type", expected},
			rosterCauseInContext(err, mismatch, fmt.Sprintf("the retained record field %q is not %s", mismatch.Field, expected))
	}
	return []any{"cause_type", "untyped"}, safeRosterErrorText(err.Error())
}

// rosterCauseInContext keeps the text wrapped around inner (which call, which
// file) and puts description in place of inner's own text. Wrapping that does
// not end with inner's text is dropped rather than risk repeating it.
func rosterCauseInContext(err, inner error, description string) string {
	prefix := ""
	if full, own := err.Error(), inner.Error(); full != own && strings.HasSuffix(full, own) {
		prefix = strings.TrimSuffix(full, own)
	}
	return safeRosterErrorText(prefix + description)
}

var (
	rosterOperationID      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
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
