package providerhost

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/provider/compatinfo"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// compatConnectSettings turns the operator's registration into the strict
// route settings record. The preset for the host kind supplies only declared
// dialect facts; everything else stays unknown until the operator probes. A
// registration is a new save, so the price rule applies: a host that is not on
// this computer is refused without a price, in the sentence the form shows.
func compatConnectSettings(c *seam.CompatConnect) (providerconfig.CompatSettings, error) {
	if c == nil {
		return providerconfig.CompatSettings{}, apiKeyRefusal(seam.CodeProtocolUnqualified, "compat_registration_missing", seam.RefusalTargetNotFound)
	}
	settings := providerconfig.CompatSettings{
		SchemaVersion: providerconfig.SchemaVersion, BaseURL: strings.TrimRight(c.BaseURL, "/"),
		DisplayName: c.DisplayName, HostKind: string(c.HostKind), PriceSource: string(c.PriceSource),
	}
	if preset, ok := compatdialect.PresetByKind(string(c.HostKind)); ok {
		settings.Dialect = preset.Dialect
	} else {
		settings.Dialect = compatdialect.Dialect{}.Normalize()
	}
	if c.PriceSource == compatdialect.PriceOperator {
		settings.OperatorPrice = &providerconfig.OperatorPrice{InputPerMillion: c.OperatorInputPerMillion, OutputPerMillion: c.OperatorOutputPerMillion,
			CachedInputPerMillion: c.OperatorCachedInputPerMillion}
	}
	if err := settings.ValidateForSave(); errors.Is(err, providerconfig.ErrCompatPriceRequired) {
		return providerconfig.CompatSettings{}, apiKeyRefusal(seam.CodeProtocolUnqualified, providerconfig.CompatPriceRequiredCause, seam.RefusalTargetNotFound)
	} else if err != nil {
		return providerconfig.CompatSettings{}, apiKeyRefusal(seam.CodeProtocolUnqualified, "compat_registration_invalid: "+err.Error(), seam.RefusalTargetNotFound)
	}
	return settings, nil
}

func compatSettingsJSON(s providerconfig.CompatSettings) json.RawMessage {
	raw, _ := json.Marshal(s)
	return raw
}

// bearerKey applies a pasted key to one request. It exists only for the
// verifying listing at Connect; the stored key is read by the credential
// authority afterwards.
type bearerKey struct{ key string }

func (bearerKey) ReferenceID() seam.CredentialReferenceID { return "" }
func (bearerKey) Generation() int64                       { return 0 }
func (bearerKey) AuthClass() seam.AuthClass               { return seam.AuthClassAPIKey }
func (b bearerKey) Apply(r *http.Request) error {
	r.Header.Set("Authorization", "Bearer "+b.key)
	return nil
}
func (bearerKey) String() string   { return "[redacted]" }
func (bearerKey) GoString() string { return "[redacted]" }

// compatConnectList verifies the key by listing the host's models. A rejected
// key is never saved; any other failure is reported as an unobserved inventory.
func compatConnectList(settings providerconfig.CompatSettings, secret []byte, log *slog.Logger, commandID seam.OpaqueID) seam.APIKeyModelLister {
	return func(ctx context.Context) (seam.APIKeyInventory, error) {
		client := &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		ctx, cancel := context.WithTimeout(ctx, keyVerifyTimeout)
		defer cancel()
		started := time.Now()
		list, err := compatinfo.ListModels(ctx, client, settings, bearerKey{string(secret)})
		host := ""
		if u, perr := url.Parse(settings.BaseURL); perr == nil {
			host = u.Hostname()
		}
		if ctx.Err() != nil && err != nil {
			return seam.APIKeyInventory{}, ctx.Err()
		}
		if err != nil {
			cause := "provider_unavailable"
			if typed, ok := asOnboardingError(err); ok {
				cause = typed
			}
			log.Warn("openai-compat connect listing failed", "effect", "the connect cannot list the endpoint's models; the operator is told the cause", "module", "providerhost", "command_id", commandID,
				"host", host, "host_kind", settings.HostKind, "cause", cause, "ms", time.Since(started).Milliseconds())
			return seam.APIKeyInventory{Models: []seam.ProviderModel{}, Cause: cause,
				AuthRejected: cause == "credential_rejected" || cause == "api_key_invalid"}, nil
		}
		log.Info("openai-compat connect listing", "module", "providerhost", "command_id", commandID,
			"host", host, "host_kind", settings.HostKind, "model_count", len(list.Models), "ms", time.Since(started).Milliseconds())
		return seam.APIKeyInventory{Models: list.Models, Observed: true}, nil
	}
}

func asOnboardingError(err error) (string, bool) {
	var typed *onboardingkey.Error
	if errors.As(err, &typed) && typed != nil && typed.Cause != "" {
		return typed.Cause, true
	}
	return "", false
}

// compatdialectSummary renders each dialect field as name=state:value for the
// receipt, so an assumed (unknown) field is visible in the log.
func compatdialectSummary(d compatdialect.Dialect) string {
	parts := make([]string, 0, 6)
	for _, nf := range d.Fields() {
		parts = append(parts, nf.Name+"="+string(nf.Field.State)+":"+nf.Field.Value)
	}
	return strings.Join(parts, " ")
}

// verifyCompatKey lists the account's own host with a replacement key, exactly
// as Connect does, and returns the model count or the closed cause.
func (a *AccountAdmin) verifyCompatKey(ctx context.Context, route providerconfig.Route, secret []byte, commandID seam.OpaqueID) (int, string) {
	settings, err := providerconfig.DecodeCompatSettings(route.Settings)
	if err != nil {
		return 0, "provider_unavailable"
	}
	inventory, err := compatConnectList(settings, secret, a.log, commandID)(ctx)
	if err != nil {
		return 0, "request_timeout"
	}
	return len(inventory.Models), inventory.Cause
}
