package appserver

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CapturedAuthSession is the one-shot authentication gate for one initialized
// app-server process. It deliberately retains no token or account strings.
type CapturedAuthSession struct {
	conn      *Conn
	home      string
	accountID string

	state          atomic.Uint32
	failure        atomic.Pointer[capturedAuthFailure]
	tokenRefresher atomic.Pointer[capturedTokenRefresher]
	refreshOnce    sync.Once
	refreshSlot    chan struct{}
}

type capturedAuthFailure struct{ cause string }

const (
	authStateFresh uint32 = iota
	authStateApplying
	authStateReady
	authStateFailed
)

const (
	AuthStateFresh    = "fresh"
	AuthStateApplying = "applying"
	AuthStateReady    = "ready"
	AuthStateFailed   = "failed"
)

// CapturedAuthError contains only a bounded cause and, for protocol failures,
// the numeric server code. It never includes a remote message or subject.
type CapturedAuthError struct {
	Cause          string
	Code           int64
	ProviderStatus string
	CauseChain     []string
	requestErr     error // Only context cancellation/deadline identity; never a provider payload.
}

func (e *CapturedAuthError) Error() string {
	if e == nil {
		return "codex auth gate: failure"
	}
	cause := e.Cause
	if !validAuthCause(cause) {
		cause = "auth_failed"
	}
	if cause == "context_compaction_request_rejected" {
		return fmt.Sprintf("codex app-server refused native context compaction (code %d)", e.Code)
	}
	if strings.HasPrefix(cause, "request_") {
		return fmt.Sprintf("codex request: %s (code %d)", cause, e.Code)
	}
	if e.Code != 0 {
		return fmt.Sprintf("codex auth gate: %s (code %d)", cause, e.Code)
	}
	return "codex auth gate: " + cause
}

func authError(cause string) error { return &CapturedAuthError{Cause: cause} }

// NewCapturedAuthSession installs exactly one gate on conn. The process home
// is checked against the caller's absolute lease before installation.
func NewCapturedAuthSession(conn *Conn, expectedHome string) (*CapturedAuthSession, error) {
	if conn == nil {
		return nil, authError("invalid")
	}
	expected, ok := cleanAbsoluteHome(expectedHome)
	if !ok {
		return nil, authError("invalid_home")
	}
	actual, ok := cleanAbsoluteHome(conn.Init.CodexHome)
	if !ok || !sameHome(expected, actual) {
		return nil, authError("home_mismatch")
	}
	if conn.opts.Capabilities == nil || !conn.opts.Capabilities.ExperimentalAPI {
		return nil, authError("experimental_api_required")
	}
	select {
	case <-conn.Done():
		return nil, authError("closed")
	default:
	}

	gate := &CapturedAuthSession{conn: conn, home: expected}
	gate.state.Store(authStateFresh)
	if !conn.authGate.CompareAndSwap(nil, gate) {
		return nil, authError("duplicate_gate")
	}
	select {
	case <-conn.Done():
		gate.fail("closed")
		return nil, authError("closed")
	default:
	}
	return gate, nil
}

func cleanAbsoluteHome(home string) (string, bool) {
	if home == "" || !filepath.IsAbs(home) {
		return "", false
	}
	clean := filepath.Clean(home)
	return clean, clean != "." && filepath.IsAbs(clean)
}

func sameHome(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// State is a bounded snapshot of the gate state.
func (s *CapturedAuthSession) State() string {
	if s == nil {
		return AuthStateFailed
	}
	switch s.state.Load() {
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

// ApplyChatGPTAuth applies one captured access token to this process. The
// strings are used only during this call and are not retained by the gate.
func (s *CapturedAuthSession) ApplyChatGPTAuth(ctx context.Context, accessToken, accountID string) error {
	if s == nil || s.conn == nil {
		return authError("invalid")
	}
	if !s.state.CompareAndSwap(authStateFresh, authStateApplying) {
		return s.stateError("duplicate_authentication")
	}
	s.transition(AuthStateFresh, AuthStateApplying, "")
	defer func() {
		accessToken = ""
		accountID = ""
	}()

	if ctx == nil {
		return s.fail("invalid_context")
	}
	if cause := contextErr(ctx); cause != "" {
		return s.fail(cause)
	}
	if accessToken == "" || len(accessToken) > seam.MaxCodexAccessTokenBytes || accountID == "" || len(accountID) > 256 {
		return s.fail("invalid_credentials")
	}
	if cause := validateCapturedToken(accessToken); cause != "" {
		return s.fail(cause)
	}
	s.accountID = accountID
	if cause := s.connectionState(); cause != "" {
		return s.fail(cause)
	}

	var login capturedAuthLoginResult
	err := s.conn.Do(ctx, "account/login/start", capturedAuthLoginParams{
		Type:             "chatgptAuthTokens",
		AccessToken:      accessToken,
		ChatGPTAccountID: accountID,
	}, &login)
	if err != nil {
		return s.fail(rpcOrContextError(ctx, err))
	}
	if cause := s.connectionState(); cause != "" {
		return s.fail(cause)
	}
	if login.Type != "chatgptAuthTokens" {
		return s.fail("login_shape")
	}

	var account capturedAuthReadResult
	err = s.conn.Do(ctx, "account/read", capturedAuthReadParams{RefreshToken: false}, &account)
	if err != nil {
		return s.fail(rpcOrContextError(ctx, err))
	}
	if cause := s.connectionState(); cause != "" {
		return s.fail(cause)
	}
	if account.Account == nil || account.Account.Type != "chatgpt" || account.WorkspaceRouting == nil || account.WorkspaceRouting.ChatGPTAccountID == "" {
		return s.fail("account_shape")
	}
	if account.WorkspaceRouting.ChatGPTAccountID != accountID {
		return s.fail("account_mismatch")
	}
	if !s.state.CompareAndSwap(authStateApplying, authStateReady) {
		return s.stateError("auth_invalidated")
	}
	s.transition(AuthStateApplying, AuthStateReady, "")
	return nil
}

func (s *CapturedAuthSession) connectionState() string {
	select {
	case <-s.conn.Done():
		return "closed"
	default:
	}
	if s.state.Load() == authStateFailed {
		return s.failureCause()
	}
	return ""
}

func contextErr(ctx context.Context) string {
	select {
	case <-ctx.Done():
		return "canceled"
	default:
		return ""
	}
}

func rpcOrContextError(ctx context.Context, err error) string {
	if ctx != nil {
		if ctx.Err() != nil {
			return "canceled"
		}
	}
	if isClosedCause(err) {
		return "closed"
	}
	return "rpc_failure"
}

func isClosedCause(err error) bool {
	return err != nil && strings.Contains(err.Error(), "connection closed")
}

func (s *CapturedAuthSession) fail(cause string) error {
	if cause == "" {
		cause = "auth_failed"
	}
	if !validAuthCause(cause) {
		cause = "auth_failed"
	}
	s.failure.CompareAndSwap(nil, &capturedAuthFailure{cause: cause})
	for {
		state := s.state.Load()
		if state == authStateFailed {
			return s.stateError("")
		}
		if s.state.CompareAndSwap(state, authStateFailed) {
			s.transition(stateName(state), AuthStateFailed, cause)
			return &CapturedAuthError{Cause: cause}
		}
	}
}

func validAuthCause(cause string) bool {
	switch cause {
	case "invalid", "invalid_home", "home_mismatch", "experimental_api_required", "duplicate_gate", "duplicate_authentication", "closed", "process_closed", "canceled", "invalid_context", "invalid_credentials", "token_expired", "token_shape", "rpc_failure", "login_shape", "account_shape", "account_mismatch", "token_refresh_required", "auth_invalidated", "auth_failed", "method_refused", "request_canceled", "request_rejected", "request_capacity_unavailable", "request_protocol_failure", "context_compaction_request_rejected", "not_authenticated", "turn_not_active", "turn_id_mismatch", "interrupt_invalid_request", "refresh_unavailable", "refresh_identity_mismatch", "refresh_response_invalid", "refresh_environment_failed", "refresh_random_failed", "refresh_child_start_failed", "refresh_rpc_failed", "refresh_child_close_failed":
		return true
	default:
		return false
	}
}

func (s *CapturedAuthSession) failureCause() string {
	if f := s.failure.Load(); f != nil && validAuthCause(f.cause) {
		return f.cause
	}
	return "auth_failed"
}

func (s *CapturedAuthSession) stateError(fallback string) error {
	cause := s.failureCause()
	if s.state.Load() != authStateFailed {
		cause = fallback
	}
	if cause == "" {
		cause = fallback
	}
	if cause == "" {
		cause = "auth_failed"
	}
	return &CapturedAuthError{Cause: cause}
}
