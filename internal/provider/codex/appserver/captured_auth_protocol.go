package appserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func stateName(state uint32) string {
	switch state {
	case authStateFresh:
		return AuthStateFresh
	case authStateApplying:
		return AuthStateApplying
	case authStateReady:
		return AuthStateReady
	default:
		return AuthStateFailed
	}
}

func (s *CapturedAuthSession) transition(from, to, cause string) {
	if cause == "" {
		cause = "none"
	}
	// The diagnostic fields are fixed state/cause values; no credential or
	// protocol payload is attached.
	logAuthTransition(s.conn.PID(), from, to, cause)
}

// Do is the managed transport surface. Only documented thread/turn methods
// are reachable after external-token authentication succeeds.
func (s *CapturedAuthSession) Do(ctx context.Context, method string, params, out any) error {
	if s == nil || s.conn == nil {
		return authError("invalid")
	}
	if s.state.Load() != authStateReady {
		if s.state.Load() == authStateFailed {
			return s.stateError("not_authenticated")
		}
		return authError("not_authenticated")
	}
	if ctx == nil {
		return authError("invalid_context")
	}
	if cause := contextErr(ctx); cause != "" {
		if s.conn.opts.SharedParticipants && s.state.Load() == authStateReady {
			return &CapturedAuthError{Cause: "request_canceled", requestErr: ctx.Err()}
		}
		_ = s.fail(cause)
		return s.stateError(cause)
	}
	if cause := s.connectionState(); cause != "" {
		_ = s.fail(cause)
		return s.stateError(cause)
	}
	if !allowedCapturedMethod(method) {
		return authError("method_refused")
	}
	before := stateName(s.state.Load())
	if err := s.conn.Do(ctx, method, params, out); err != nil {
		code := rpcCode(err)
		logRequestRejection(s.conn.PID(), method, err)
		requestCanceled := errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
		if !requestCanceled {
			if cause, ok := interruptRPCCause(method, err); ok {
				if s.state.Load() != authStateReady {
					return s.stateError("auth_invalidated")
				}
				if unavailable := s.connectionState(); unavailable != "" {
					return s.fail(unavailable)
				}
				logAuthRPC(s.conn.PID(), method, before, AuthStateReady, cause, rpcStatus(code))
				return &CapturedAuthError{Cause: cause, Code: code}
			}
		}
		if s.conn.opts.SharedParticipants && s.state.Load() == authStateReady {
			if s.conn.transportFailed() || s.connectionState() != "" {
				return s.fail("closed")
			}
			cause := "request_protocol_failure"
			var refusal rpcError
			if errors.As(err, &refusal) {
				cause = "request_rejected"
			}
			if errors.Is(err, errRequestCapacity) {
				cause = "request_capacity_unavailable"
			}
			if method == MethodThreadCompactStart && (code == -32600 || code == -32601 || code == -32602) {
				cause = "context_compaction_request_rejected"
			}
			if requestCanceled {
				cause = "request_canceled"
			}
			logAuthRPC(s.conn.PID(), method, before, AuthStateReady, cause, rpcStatus(code))
			rejection := &CapturedAuthError{Cause: cause, Code: code}
			if requestCanceled {
				rejection.requestErr = context.Canceled
				if errors.Is(err, context.DeadlineExceeded) {
					rejection.requestErr = context.DeadlineExceeded
				}
			}
			if method == MethodTurnStart {
				rejection.CauseChain = turnStartRejectionDetail(err)
			} else if method == MethodThreadResume {
				rejection.CauseChain = threadResumeRejectionDetail(err)
			}
			return rejection
		}
		cause := rpcOrContextError(ctx, err)
		logAuthRPC(s.conn.PID(), method, before, AuthStateFailed, cause, rpcStatus(code))
		_ = s.fail(cause)
		return &CapturedAuthError{Cause: cause, Code: code}
	}
	if s.state.Load() != authStateReady {
		return s.stateError("auth_invalidated")
	}
	return nil
}

func allowedCapturedMethod(method string) bool {
	switch method {
	case MethodModelList, MethodThreadStart, MethodThreadResume, MethodThreadRead, MethodThreadSettingsUpdate, "thread/turns/list", "thread/items/list", MethodThreadCompactStart, MethodThreadUnsubscribe, MethodTurnStart, MethodTurnSteer, MethodTurnInterrupt:
		return true
	default:
		return false
	}
}

const rpcInvalidRequest int64 = -32600

func interruptRPCCause(method string, err error) (string, bool) {
	if method != MethodTurnInterrupt || rpcCode(err) != rpcInvalidRequest {
		return "", false
	}
	var rpc rpcError
	if !errors.As(err, &rpc) {
		return "interrupt_invalid_request", true
	}
	message := strings.ToLower(rpc.Message)
	switch {
	case strings.Contains(message, "no active turn to interrupt"):
		return "turn_not_active", true
	case strings.Contains(message, "expected active turn id") && strings.Contains(message, "but found"):
		return "turn_id_mismatch", true
	default:
		return "interrupt_invalid_request", true
	}
}

func rpcStatus(code int64) string {
	if code == 0 {
		return ""
	}
	return "rpc:" + strconv.FormatInt(code, 10)
}

func rpcCode(err error) int64 {
	var rpc rpcError
	if errors.As(err, &rpc) {
		return rpc.Code
	}
	return 0
}

// Close invalidates authentication before closing the underlying process.
func (s *CapturedAuthSession) Close() error {
	if s == nil || s.conn == nil {
		return authError("invalid")
	}
	_ = s.fail("closed")
	return s.conn.Close()
}

type capturedAuthLoginParams struct {
	Type             string `json:"type"`
	AccessToken      string `json:"accessToken"`
	ChatGPTAccountID string `json:"chatgptAccountId"`
}

type capturedAuthLoginResult struct {
	Type string `json:"type"`
}

type capturedAuthReadParams struct {
	RefreshToken bool `json:"refreshToken"`
}

type capturedAuthReadResult struct {
	Account          *capturedAuthAccount      `json:"account"`
	WorkspaceRouting *capturedWorkspaceRouting `json:"workspaceRouting"`
}

type capturedAuthAccount struct {
	Type string `json:"type"`
}

type capturedWorkspaceRouting struct {
	ChatGPTAccountID string `json:"chatgptAccountId"`
}

func validateCapturedToken(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return "token_shape"
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "token_shape"
	}
	var claims struct {
		Exp json.Number `json:"exp"`
	}
	dec := json.NewDecoder(strings.NewReader(string(payload)))
	dec.UseNumber()
	if err := dec.Decode(&claims); err != nil || claims.Exp == "" {
		return "token_shape"
	}
	if exp, err := claims.Exp.Int64(); err != nil || exp <= 0 {
		return "token_shape"
	}
	return ""
}

var _ seam.CodexAuthTarget = (*CapturedAuthSession)(nil)
