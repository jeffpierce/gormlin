package compatinfo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ErrNotAvailable is not a failure: this host exposes no account state.
var ErrNotAvailable = errors.New("account state is not available for this host")

// AccountState is OpenRouter's GET /key data, informational only (never a
// dispatch gate). A nil number is unknown or, for Limit, unlimited. Label can
// carry a partial key and must not be logged.
type AccountState struct {
	Label          string    `json:"label,omitempty"`
	Limit          *float64  `json:"limit,omitempty"`
	LimitRemaining *float64  `json:"limit_remaining,omitempty"`
	Usage          *float64  `json:"usage,omitempty"`
	UsageDaily     *float64  `json:"usage_daily,omitempty"`
	UsageWeekly    *float64  `json:"usage_weekly,omitempty"`
	UsageMonthly   *float64  `json:"usage_monthly,omitempty"`
	IsFreeTier     *bool     `json:"is_free_tier,omitempty"`
	ObservedAt     time.Time `json:"observed_at"`
}

// AccountInfo reads account state; only HostKind openrouter has it.
func AccountInfo(ctx context.Context, client *http.Client, settings providerconfig.CompatSettings,
	cred seam.HTTPCredentialHandle) (AccountState, error) {
	host := hostOf(settings.BaseURL)
	if settings.HostKind != compatdialect.KindOpenRouter {
		slog.Info("compat account state not available", "module", "provider.compatinfo", "host", host,
			"step", "account_state", "outcome", "not_available", "host_kind", settings.HostKind)
		return AccountState{}, ErrNotAvailable
	}
	started := time.Now()
	raw, _, err := get(ctx, client, settings.BaseURL, "/key", "compatinfo.key", cred)
	if err != nil {
		slog.Info("compat account state failed", "module", "provider.compatinfo", "host", host, "step", "account_state",
			"outcome", "failed", "cause", Cause(err), "status", statusOf(err), "duration_ms", time.Since(started).Milliseconds())
		return AccountState{}, err
	}
	var body struct {
		Data *struct {
			Label          string   `json:"label"`
			Limit          *float64 `json:"limit"`
			LimitRemaining *float64 `json:"limit_remaining"`
			Usage          *float64 `json:"usage"`
			UsageDaily     *float64 `json:"usage_daily"`
			UsageWeekly    *float64 `json:"usage_weekly"`
			UsageMonthly   *float64 `json:"usage_monthly"`
			IsFreeTier     *bool    `json:"is_free_tier"`
		} `json:"data"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if decoder.Decode(&body) != nil || decoder.Decode(&struct{}{}) != io.EOF || body.Data == nil {
		err = typed(CauseInventoryInvalid, 0)
		slog.Info("compat account state failed", "module", "provider.compatinfo", "host", host, "step", "account_state",
			"outcome", "failed", "cause", CauseInventoryInvalid, "duration_ms", time.Since(started).Milliseconds())
		return AccountState{}, err
	}
	d := body.Data
	state := AccountState{Label: d.Label, Limit: d.Limit, LimitRemaining: d.LimitRemaining, Usage: d.Usage,
		UsageDaily: d.UsageDaily, UsageWeekly: d.UsageWeekly, UsageMonthly: d.UsageMonthly,
		IsFreeTier: d.IsFreeTier, ObservedAt: time.Now().UTC()}
	slog.Info("compat account state read", "module", "provider.compatinfo", "host", host, "step", "account_state",
		"outcome", "ok", "has_limit", d.Limit != nil, "free_tier", d.IsFreeTier != nil && *d.IsFreeTier,
		"duration_ms", time.Since(started).Milliseconds())
	return state, nil
}
