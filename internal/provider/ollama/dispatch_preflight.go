package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/ollamatags"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// qualifyDispatch observes route status and model facts before sending. Only
// positive evidence stops dispatch: the exact model targets another
// destination, the relay reports cloud turned off or a different or
// unconfirmed account (relay_status.go), or the connection to Ollama never
// opened (nothing could reach it, so the chat request would not either).
// Incomplete status, inventory and show metadata remain advisory and are
// logged at WARN with their cause.
func (a *Adapter) qualifyDispatch(ctx context.Context, log *slog.Logger, c seam.CredentialHandle) (dispatchFacts, error) {
	facts := dispatchFacts{tools: toolsUnreported}
	u := diag.UnitFrom(ctx)
	if a.relay {
		if err := a.qualifyRelayStatus(ctx, log, c); err != nil {
			return facts, err
		}
	}
	models, _, inventoryErr := a.list(ctx, c, false)
	var selected *ollamatags.Model
	if inventoryErr != nil {
		if ctx.Err() != nil {
			return facts, ctx.Err()
		}
		if kind := unreachableKind(inventoryErr); kind != "" {
			return facts, a.unreachable(kind)
		}
		a.noteModelAdvice(u, log, "inventory", "unavailable", inventoryErr)
	} else {
		for i := range models {
			if models[i].ID() == a.binding.VendorModelID {
				selected = &models[i]
				break
			}
		}
		if selected == nil {
			a.noteModelAdvice(u, log, "inventory", "selected_model_absent", nil)
		} else if err := a.qualifyObservedDestination(*selected); err != nil {
			return facts, err
		} else {
			a.noteModelAdvice(u, log, "inventory", "selected_model_observed", nil)
		}
	}
	if selected != nil {
		if selected.Size > 0 {
			facts.modelSize, facts.modelSizeSource = selected.Size, "api_tags"
		}
		if selected.Details.ContextLength != nil && *selected.Details.ContextLength > 0 {
			facts.trainedContext = *selected.Details.ContextLength
		}
	}
	body, _ := json.Marshal(map[string]string{"model": a.binding.VendorModelID})
	var show showWire
	if _, err := a.metadata(ctx, http.MethodPost, "/api/show", body, c, &show); err != nil {
		if ctx.Err() != nil {
			return facts, ctx.Err()
		}
		if kind := unreachableKind(err); kind != "" {
			return facts, a.unreachable(kind)
		}
		a.noteModelAdvice(u, log, "show", "unavailable", err)
		facts.destination = a.observeDestination(u, selected, showWire{})
		return facts, nil
	}
	facts = show.facts()
	if selected != nil {
		if facts.modelSize <= 0 && selected.Size > 0 {
			facts.modelSize, facts.modelSizeSource = selected.Size, "api_tags"
		}
		if facts.trainedContext <= 0 && selected.Details.ContextLength != nil && *selected.Details.ContextLength > 0 {
			facts.trainedContext = *selected.Details.ContextLength
		}
	}
	switch err := a.qualifyObservedDestination(ollamatags.Model{RemoteModel: show.RemoteModel, RemoteHost: show.RemoteHost}); {
	case err != nil:
		return facts, err
	case a.relay && localBlobSource(show.Modelfile):
		a.noteModelAdvice(u, log, "show", "positive_local_blob_source", nil)
		return facts, fail("relay_local_model_confirmed")
	case show.Capabilities == nil:
		a.noteModelAdvice(u, log, "show", "capabilities_unreported", nil)
	case !hasCapability(show.Capabilities, "completion"):
		a.noteModelAdvice(u, log, "show", "completion_not_advertised", nil)
	default:
		a.noteModelAdvice(u, log, "show", "completion_advertised", nil)
	}
	facts.destination = a.observeDestination(u, selected, show)
	return facts, nil
}

// observeDestination names where the daemon reported the selected model runs:
// remote when its inventory entry or show reply carries remote coordinates,
// local when the inventory lists it without them or show names a local weight
// file, and "" when neither read said. The direct cloud API serves every model
// itself, so it records none. Valuation prefers this over the model's name.
func (a *Adapter) observeDestination(u *diag.Unit, selected *ollamatags.Model, show showWire) seam.ObservedDestination {
	if !a.local && !a.relay {
		return ""
	}
	destination, basis := seam.ObservedDestination(""), "not_observed"
	switch {
	case show.RemoteModel != "" || show.RemoteHost != "":
		destination, basis = seam.DestinationRemote, "api_show_remote_coordinates"
	case selected != nil && (selected.RemoteModel != "" || selected.RemoteHost != ""):
		destination, basis = seam.DestinationRemote, "api_tags_remote_coordinates"
	case selected != nil:
		destination, basis = seam.DestinationLocal, "api_tags_without_remote_coordinates"
	case localBlobSource(show.Modelfile):
		destination, basis = seam.DestinationLocal, "api_show_local_weight_file"
	}
	u.Set("destination", destination)
	u.Set("destination_basis", basis)
	return destination
}

func (a *Adapter) qualifyObservedDestination(m ollamatags.Model) error {
	if a.local && (m.RemoteModel != "" || m.RemoteHost != "") {
		return fail("remote_model_prohibited_on_local_route")
	}
	if a.relay && m.RemoteHost != "" && !exactCloudOrigin(m.RemoteHost) {
		return fail("relay_model_destination_mismatch")
	}
	return nil
}

// noteModelAdvice records one pre-send observation on the preparation event.
// A missing observation also warns once per model and source: dispatch
// continues, but tool, thinking and context facts for this exact request are
// then unknown, and the cause says why.
func (a *Adapter) noteModelAdvice(u *diag.Unit, log *slog.Logger, source, observation string, err error) {
	u.Set("observed."+source, observation)
	if err != nil {
		u.Set("observed."+source+"_cause", causeText(err))
	}
	if observation == "unavailable" {
		warnOnce(log, "dispatch_obs|"+string(a.binding.ModelBindingID)+"|"+source+"|"+observation, "ollama model dispatch observation",
			"model_binding_id", a.binding.ModelBindingID, "source", source, "observation", observation, "cause", boundedError(err),
			"consequence", "dispatch continues with this model's "+source+" facts unknown")
	}
}

// causeText is boundedError's code when the adapter named one, and the error's
// own text otherwise, so an unnamed cause is never reduced to a placeholder.
func causeText(err error) string {
	if code := boundedError(err); code != "observation_failed" {
		return code
	}
	return err.Error()
}

func boundedError(err error) string {
	var adapterErr *Error
	if errors.As(err, &adapterErr) {
		if adapterErr.Kind != "" {
			return adapterErr.Reason + ":" + adapterErr.Kind
		}
		return adapterErr.Reason
	}
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		if httpErr.ProviderErrorCode != "" {
			return fmt.Sprintf("http_status_%d:%s", httpErr.Code, httpErr.ProviderErrorCode)
		}
		return fmt.Sprintf("http_status_%d", httpErr.Code)
	}
	return "observation_failed"
}
