package appserver

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type capturedTokenRefresher struct {
	call func(context.Context, string) (string, string, string, error)
}

type tokenRefreshRequest struct {
	Reason            string `json:"reason"`
	PreviousAccountID string `json:"previousAccountId,omitempty"`
}

type tokenRefreshResponse struct {
	AccessToken      string  `json:"accessToken"`
	ChatGPTAccountID string  `json:"chatgptAccountId"`
	ChatGPTPlanType  *string `json:"chatgptPlanType,omitempty"`
}

// SetTokenRefresher installs one source-owned refresh operation before the
// external-token login. The callback's returned secret is used for one reply.
func (s *CapturedAuthSession) SetTokenRefresher(call func(context.Context, string) (string, string, string, error)) error {
	if s == nil || s.conn == nil || call == nil || s.state.Load() != authStateFresh {
		return authError("refresh_unavailable")
	}
	if !s.tokenRefresher.CompareAndSwap(nil, &capturedTokenRefresher{call: call}) {
		return authError("refresh_unavailable")
	}
	return nil
}

func (s *CapturedAuthSession) answerTokenRefresh(raw json.RawMessage) (any, error) {
	return s.answerTokenRefreshContext(context.Background(), raw)
}

func (s *CapturedAuthSession) answerTokenRefreshContext(parent context.Context, raw json.RawMessage) (any, error) {
	if s == nil || s.state.Load() != authStateReady {
		return nil, authError("not_authenticated")
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	s.refreshOnce.Do(func() { s.refreshSlot = make(chan struct{}, 1) })
	select {
	case s.refreshSlot <- struct{}{}:
		defer func() { <-s.refreshSlot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if s.state.Load() != authStateReady || ctx.Err() != nil {
		return nil, authError("closed")
	}
	var request tokenRefreshRequest
	if json.Unmarshal(raw, &request) != nil || request.Reason != "unauthorized" {
		return nil, authError("refresh_response_invalid")
	}
	if request.PreviousAccountID != "" && request.PreviousAccountID != s.accountID {
		return nil, authError("refresh_identity_mismatch")
	}
	refresher := s.tokenRefresher.Load()
	if refresher == nil || refresher.call == nil {
		return nil, authError("refresh_unavailable")
	}
	token, account, plan, err := refresher.call(ctx, request.PreviousAccountID)
	if err == nil {
		err = ctx.Err()
	}
	defer func() { token, account, plan = "", "", "" }()
	if err != nil {
		logTokenRefreshFailure(err)
		if classified := classifiedRefreshError(err); classified != nil {
			return nil, classified
		}
		return nil, authError("refresh_unavailable")
	}
	if token == "" || len(token) > 128*1024 || account == "" || account != s.accountID {
		return nil, authError("refresh_identity_mismatch")
	}
	if cause := validateCapturedToken(token); cause != "" {
		return nil, authError("refresh_response_invalid")
	}
	response := tokenRefreshResponse{AccessToken: token, ChatGPTAccountID: account}
	if plan != "" {
		response.ChatGPTPlanType = &plan
	}
	return response, nil
}

func logTokenRefreshFailure(err error) {
	cause := "refresh_unavailable"
	status := ""
	var chain []string
	var auth *CapturedAuthError
	if errors.As(err, &auth) && auth != nil && validAuthCause(auth.Cause) {
		cause = auth.Cause
		status, chain = auth.ProviderStatus, auth.CauseChain
	} else {
		var typed seam.TypedError
		if errors.As(err, &typed) && typed.UnderlyingCause.Source == "provider.codex.auth" && validAuthCause(typed.UnderlyingCause.Type) {
			cause = typed.UnderlyingCause.Type
			status, chain = typed.UnderlyingCause.ProviderStatus, typed.UnderlyingCause.CauseChain
		}
	}
	slog.Warn("codex token refresh did not complete", "module", "provider.codex.auth", "effect", "sign-in may expire and not survive the session",
		"cause_type", cause, "provider_status", status, "cause_chain", chain, "result", "request_rejected")
}

func classifiedRefreshError(err error) *CapturedAuthError {
	var auth *CapturedAuthError
	if errors.As(err, &auth) && auth != nil && validAuthCause(auth.Cause) {
		return &CapturedAuthError{Cause: auth.Cause, Code: auth.Code, ProviderStatus: auth.ProviderStatus, CauseChain: append([]string(nil), auth.CauseChain...)}
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Source == "provider.codex.auth" && validAuthCause(typed.UnderlyingCause.Type) {
		return &CapturedAuthError{Cause: typed.UnderlyingCause.Type, ProviderStatus: typed.UnderlyingCause.ProviderStatus,
			CauseChain: append([]string(nil), typed.UnderlyingCause.CauseChain...)}
	}
	return nil
}
