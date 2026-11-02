package compatinfo

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ListModels reads GET {base_url}/models. Fields a host does not state stay
// unknown (nil); a failed listing is an error, never an empty list.
func ListModels(ctx context.Context, client *http.Client, settings providerconfig.CompatSettings,
	cred seam.HTTPCredentialHandle) (seam.ProviderModelList, error) {
	started := time.Now()
	host := hostOf(settings.BaseURL)
	raw, header, err := get(ctx, client, settings.BaseURL, "/models", "compatinfo.models", cred)
	if err != nil {
		logListing(host, started, 0, Cause(err), err)
		return seam.ProviderModelList{}, err
	}
	var body struct {
		Data []json.RawMessage `json:"data"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if decoder.Decode(&body) != nil || decoder.Decode(&struct{}{}) != io.EOF || body.Data == nil {
		err = typed(CauseInventoryInvalid, 0)
		logListing(host, started, 0, CauseInventoryInvalid, err)
		return seam.ProviderModelList{}, err
	}
	models, skipped, truncated := decodeModels(body.Data, settings, host)
	slog.Info("compat model listing decoded", "module", "provider.compatinfo", "host", host, "step", "model_listing",
		"models", len(models), "skipped", skipped, "truncated", truncated, "price_source", settings.PriceSource,
		"duration_ms", time.Since(started).Milliseconds())
	return seam.ProviderModelList{Models: models, ProviderRequestID: requestID(header)}, nil
}

func requestID(h http.Header) string {
	for _, k := range []string{"x-request-id", "request-id", "x-or-request-id"} {
		if v := h.Get(k); v != "" && len(v) <= 128 {
			return v
		}
	}
	return ""
}

func logListing(host string, started time.Time, count int, cause string, err error) {
	status := statusOf(err)
	slog.Info("compat model listing failed", "module", "provider.compatinfo", "host", host, "step", "model_listing",
		"outcome", "failed", "cause", cause, "status", status, "models", count, "duration_ms", time.Since(started).Milliseconds())
}
