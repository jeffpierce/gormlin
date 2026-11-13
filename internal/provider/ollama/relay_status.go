package ollama

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// cloudStatus reads the Ollama app's cloud switch from /api/status. disabled
// is nil when the reply does not carry cloud.disabled; err is the read's own
// failure, including the credential handle's account check.
func (a *Adapter) cloudStatus(ctx context.Context, c seam.CredentialHandle) (*bool, error) {
	var status struct {
		Cloud *struct {
			Disabled *bool `json:"disabled"`
		} `json:"cloud"`
	}
	if _, err := a.metadata(ctx, http.MethodGet, "/api/status", nil, c, &status); err != nil {
		return nil, err
	}
	if status.Cloud == nil {
		return nil, nil
	}
	return status.Cloud.Disabled, nil
}

// cloudEnabled is discovery's reading of the cloud switch: anything short of a
// confirmed "enabled" becomes the note on every listed model.
func (a *Adapter) cloudEnabled(ctx context.Context, c seam.CredentialHandle) error {
	disabled, err := a.cloudStatus(ctx, c)
	if err != nil {
		if accountRefusal(err) {
			return err // the account check's own cause, not a status read failure
		}
		return preflightFail("relay_cloud_status_unavailable", err)
	}
	if disabled == nil {
		return fail("relay_cloud_status_unavailable")
	}
	if *disabled {
		return fail("relay_cloud_disabled")
	}
	return nil
}

// qualifyRelayStatus stops a relay send only on positive evidence: the Ollama
// app reports cloud turned off, the signed-in account differs from the
// enrolled one or cannot be confirmed, or the connection to the app never
// opened. A status read that fails after connecting, or a reply without
// cloud.disabled, is advisory: the send continues and the app's own answer to
// the chat request decides.
func (a *Adapter) qualifyRelayStatus(ctx context.Context, log *slog.Logger, c seam.CredentialHandle) error {
	disabled, err := a.cloudStatus(ctx, c)
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	observation, stop := "cloud_enabled", error(nil)
	switch {
	case err != nil && accountRefusal(err):
		observation, stop = "account_refused", err
	case err != nil && unreachableKind(err) != "":
		observation, stop = "unreachable", a.unreachable(unreachableKind(err))
	case err != nil:
		warnOnce(log, "dispatch_obs|"+string(a.binding.ModelBindingID)+"|status|unavailable", "ollama relay cloud status unavailable",
			"model_binding_id", a.binding.ModelBindingID, "source", "status", "observation", "unavailable", "decision", "send_continues",
			"cause", boundedError(err), "effect", "the turn is sent; if cloud is off in the Ollama app, the app's own error is shown")
		return nil
	case disabled == nil:
		warnOnce(log, "dispatch_obs|"+string(a.binding.ModelBindingID)+"|status|unreported", "ollama relay cloud status unavailable",
			"model_binding_id", a.binding.ModelBindingID, "source", "status", "observation", "cloud_disabled_unreported", "decision", "send_continues",
			"cause", "status_reply_without_cloud_disabled", "effect", "the turn is sent; if cloud is off in the Ollama app, the app's own error is shown")
		return nil
	case *disabled:
		observation, stop = "cloud_disabled", fail("relay_cloud_disabled")
	}
	decision := "send_continues"
	if stop != nil {
		decision = "send_refused"
	}
	log.Info("ollama relay cloud status observed", "model_binding_id", a.binding.ModelBindingID, "source", "status",
		"observation", observation, "decision", decision)
	return stop
}

// accountRefusal reports the credential handle's own account check: the
// signed-in account differs from the enrolled one, or cannot be confirmed.
func accountRefusal(err error) bool {
	var e *Error
	return errors.As(err, &e) && (e.Reason == "relay_account_mismatch" || e.Reason == "relay_account_unavailable")
}
