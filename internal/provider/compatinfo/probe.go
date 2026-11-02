package compatinfo

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Probe is the operator-run test connection: a model listing, then one tiny
// billed streamed chat to modelID. Only what it saw is Observed. A returned
// error means the probe aborted (credential rejected, cancellation); step
// failures that leave later steps possible are reported in Steps.
func Probe(ctx context.Context, client *http.Client, settings providerconfig.CompatSettings,
	cred seam.HTTPCredentialHandle, modelID string) (ProbeResult, error) {
	host := hostOf(settings.BaseURL)
	res := ProbeResult{Host: host, Model: modelID}
	finish := func(err error) (ProbeResult, error) {
		res.Dialect = res.Dialect.Normalize()
		res.Merged = settings.Dialect.Normalize().MergeObserved(res.Dialect)
		res.Changes = buildChanges(settings.Dialect, res.Dialect)
		for _, c := range res.Changes {
			slog.Info("compat probe dialect change", "module", "provider.compatinfo", "host", host, "model", modelID,
				"field", c.Name, "previous_state", c.Previous.State, "previous", c.Previous.Value, "observed", c.New.Value,
				"disagreement", c.Disagreement)
		}
		return res, err
	}

	started := time.Now()
	list, err := ListModels(ctx, client, settings, cred)
	step := ProbeStep{Name: "model_listing", OK: err == nil, DurationMS: time.Since(started).Milliseconds()}
	switch {
	case err == nil:
		res.ModelCount = len(list.Models)
		res.Dialect.ModelListing = compatdialect.Observe(compatdialect.Supported)
	case statusOf(err) == http.StatusNotFound || statusOf(err) == http.StatusMethodNotAllowed:
		step.Cause = "listing_not_supported"
		res.Dialect.ModelListing = compatdialect.Observe(compatdialect.Unsupported)
	default:
		step.Cause = Cause(err)
	}
	res.Steps = append(res.Steps, step)
	logStep(host, modelID, step, res.Dialect)
	if abort(err) {
		return finish(err)
	}

	started = time.Now()
	chat := probeChat(ctx, client, settings, modelID, cred)
	res.Dialect = res.Dialect.MergeObserved(chat.Dialect)
	step = ProbeStep{Name: "chat_stream", OK: chat.Err == nil, Cause: Cause(chat.Err), DurationMS: time.Since(started).Milliseconds()}
	res.Steps = append(res.Steps, step)
	logStep(host, modelID, step, chat.Dialect)
	if abort(chat.Err) {
		return finish(chat.Err)
	}
	return finish(nil)
}

// abort: the credential was refused or the caller cancelled, so no later step helps.
func abort(err error) bool {
	if err == nil {
		return false
	}
	var t *onboardingkey.Error
	if errors.As(err, &t) {
		return t.Cause == CauseCredentialRejected || t.Cause == CauseCredentialMissing
	}
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func logStep(host, model string, step ProbeStep, observed compatdialect.Dialect) {
	outcome := "failed"
	if step.OK {
		outcome = "ok"
	}
	args := []any{"module", "provider.compatinfo", "host", host, "model", model, "step", step.Name,
		"outcome", outcome, "cause", step.Cause, "duration_ms", step.DurationMS}
	for _, nf := range observed.Fields() {
		if nf.Field.State == compatdialect.Observed {
			args = append(args, "observed_"+nf.Name, nf.Field.Value)
		}
	}
	slog.Info("compat probe step", args...)
}
