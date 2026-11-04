package ollama

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// preflightFailure records a failure known to occur before /api/chat is sent.
// Started is false and no terminal stream event is emitted, so the message
// authority classifies it as a definite no-request failure and shows the
// refusal's named sentence (its own typed presentation, or the fixed refusal
// sentence for its reason code). A failure from client.Do stays possible-effect.
func (a *Adapter) preflightFailure(ctx context.Context, log *slog.Logger, cause error) (seam.DispatchOutcome, error) {
	started := false
	out := seam.DispatchOutcome{Started: &started}
	cause = a.presentRefusal(ctx, cause)
	reason, kind := "unclassified", ""
	var e *Error
	if errors.As(cause, &e) {
		reason, kind = e.Reason, e.Kind
	}
	if isTransportFailure(cause) {
		status := "transport_error:preflight"
		if kind != "" {
			status = "transport_error:" + kind
		}
		out.Evidence = []seam.Evidence{{Source: "ollama.preflight", ProviderStatus: status, RedactionStatus: "body_excluded"}}
	}
	if isTransportFailure(cause) {
		log.Warn("ollama request refused before sending", "reason", reason, "transport_kind", kind,
			"request_sent", false, "endpoint_host", a.host(), "effect", "turn failed; Ollama unreachable")
	} else {
		log.Info("ollama request refused before sending", "receipt", true, "reason", reason, "transport_kind", kind,
			"request_sent", false, "endpoint_host", a.host())
	}
	return out, cause
}

// presentRefusal attaches the operator sentence for refusals whose cause is a
// route or account condition rather than conversation content. Content
// refusals keep their reason code; outcome.RefusalMessage words those.
func (a *Adapter) presentRefusal(ctx context.Context, err error) error {
	var e *Error
	if !errors.As(err, &e) || e.typed != nil {
		return err
	}
	if e.Reason == "relay_account_unavailable" {
		// The relay's account check cannot tell a stopped daemon from a
		// signed-out one; one bare connection attempt can.
		if kind := a.reachability(ctx); kind != "" {
			return a.unreachable(kind)
		}
	}
	if e.Transport && e.Kind != "" {
		return a.unreachable(e.Kind)
	}
	code, message := a.refusalPresentation(e.Reason)
	if message == "" {
		return err
	}
	presented := *e
	presented.typed = &seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryExplicitPolicyOnly,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention,
		Message: message, UnderlyingCause: e.DispatchCause()}
	if code == seam.CodeCredentialUnavailable {
		presented.typed.Phase, presented.typed.CauseType = seam.PhaseCredential, seam.RefusalCredentialUnavailable
	}
	return &presented
}

func (a *Adapter) refusalPresentation(reason string) (seam.Code, string) {
	model := a.binding.VendorModelID
	switch reason {
	case "relay_account_mismatch":
		return seam.CodeCredentialUnavailable, "The Ollama app on this computer is signed into a different Ollama account than the one enrolled in Gormlin. Nothing was sent. Sign the Ollama app into the enrolled account, or enroll the signed-in account in Admin › Providers."
	case "relay_account_unavailable":
		return seam.CodeCredentialUnavailable, "Gormlin could not confirm which Ollama account the Ollama app is signed into; it may be signed out. Nothing was sent. Sign in with 'ollama signin' (or from the Ollama app), then send again."
	case "relay_cloud_disabled":
		return seam.CodeRouteUnavailable, "Ollama cloud features are turned off in the Ollama app on this computer. Nothing was sent. Turn cloud models back on in Ollama's settings, or choose a local model."
	case "relay_cloud_status_unavailable":
		return seam.CodeRouteUnavailable, "Gormlin could not read the Ollama app's cloud status. Nothing was sent. Check that the Ollama app is running and up to date, then send again."
	case "relay_local_model_confirmed":
		return seam.CodeRouteUnavailable, fmt.Sprintf("Model '%s' is stored on this computer, so it runs locally, not on Ollama cloud. Nothing was sent. Choose it under your local Ollama connection, or pick a cloud model (names ending in -cloud) here.", model)
	case "relay_model_destination_mismatch":
		return seam.CodeRouteUnavailable, fmt.Sprintf("Ollama reports that model '%s' runs somewhere other than Ollama cloud. Nothing was sent. Choose a different model.", model)
	case "remote_model_prohibited_on_local_route":
		return seam.CodeRouteUnavailable, fmt.Sprintf("Ollama reports that model '%s' runs remotely, but this connection is local-only. Nothing was sent. Choose a local model, or this model under an Ollama cloud connection.", model)
	case "kv_cache_memory_below_minimum":
		return seam.CodeRouteUnavailable, "Gormlin could not send this turn to local Ollama: its estimated KV-cache allowance is below 1,024 tokens. Nothing was sent. Choose a smaller model."
	case "trained_context_unavailable":
		return seam.CodeRouteUnavailable, "Gormlin could not determine this model's trained context, so it did not send the turn with Ollama's Modelfile default. Refresh models or set this agent's Context window in Admin, then send again."
	}
	return "", ""
}

// unreachable is the definite no-request failure for a connection that never
// opened: nothing reached Ollama, so resending once it is reachable is safe.
func (a *Adapter) unreachable(kind string) error {
	where := "the local Ollama server at " + a.host()
	action := "Start Ollama (or check its address in Admin › Providers), then send again."
	switch {
	case a.relay:
		where = "the Ollama app at " + a.host() + ", which relays Ollama cloud"
		action = "Start the Ollama app, then send again."
	case !a.local:
		where = "Ollama cloud at " + a.host()
		action = "Check this computer's internet connection, then send again."
	}
	e := &Error{Reason: "ollama_unreachable", Transport: true, Kind: kind}
	e.typed = &seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseTransport,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
		Presentation: seam.PresentationTransient, CauseType: seam.RefusalProviderUnavailable,
		Message:         fmt.Sprintf("Gormlin could not reach %s: %s. Nothing was sent. %s", where, dialKindPhrase(kind), action),
		UnderlyingCause: e.DispatchCause()}
	return e
}

// reachability opens one bare connection to the daemon's root ("Ollama is
// running"). It carries no credential and no model input. It returns the
// dial-phase kind when the connection never opened, else "".
func (a *Adapter) reachability(ctx context.Context) string {
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(probeCtx, http.MethodGet, a.base+"/", nil)
	if err != nil {
		return ""
	}
	resp, err := a.client.Do(r)
	if err != nil {
		return dialFailureKind(err)
	}
	_ = resp.Body.Close()
	return ""
}

func (a *Adapter) host() string {
	if u, err := url.Parse(a.base); err == nil && u.Host != "" {
		return u.Host
	}
	return "the configured address"
}

// credentialApplyFailure keeps the relay account check's own cause: a
// different signed-in account and an unconfirmed account need different
// operator action.
func credentialApplyFailure(err error) error {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		switch typed.UnderlyingCause.Type {
		case "account_subject_mismatch":
			return fail("relay_account_mismatch")
		case "account_reobservation_unavailable":
			return fail("relay_account_unavailable")
		}
	}
	return fail("credential_application_failed")
}

func (a *Adapter) qualifyCredential(c seam.CredentialHandle) error {
	if c == nil {
		return fail("credential_missing")
	}
	if _, ok := c.(seam.HTTPCredentialHandle); !ok {
		return fail("http_credential_required")
	}
	if a.local && c.AuthClass() != seam.AuthClassLocalPolicy {
		return fail("local_policy_credential_required")
	}
	if a.relay && c.AuthClass() != seam.AuthClassDelegatedAccount {
		return fail("delegated_account_credential_required")
	}
	if !a.local && !a.relay && c.AuthClass() != seam.AuthClassAPIKey {
		return fail("cloud_api_key_required")
	}
	return nil
}
