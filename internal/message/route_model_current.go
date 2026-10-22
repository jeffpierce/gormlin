package message

import (
	"context"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type currentRouteSelection struct {
	binding     seam.BindingCoordinate
	provider    providerSnapshot
	choice      *seam.RouteModelCoordinate
	revision    seam.ConfigRevision
	settings    seam.GeneralSettings
	settingsErr error
	failure     *seam.TypedError
}

// A config edit can land between the settings read and route qualification.
// Keep the currently leased route and an atomic settings snapshot on the same
// revision, without making the operator reselect a model.
func (a *Authority) selectCurrentRouteModel(ctx context.Context, cmd seam.SendCommand,
	revision seam.ConfigRevision, settings seam.GeneralSettings) currentRouteSelection {
	selected := currentRouteSelection{revision: revision, settings: settings}
	seen := map[string]struct{}{revision.String(): {}}
	backoff := 5 * time.Millisecond
	for {
		if err := ctx.Err(); err != nil {
			typed := runtimeAdmissionFailure("runtime_admission_cancelled")
			if err == context.DeadlineExceeded {
				typed = runtimeAdmissionFailure("runtime_admission_timeout")
			}
			selected.failure = &typed
			return selected
		}
		selected.binding, selected.provider, selected.choice, selected.failure =
			a.selectRouteModelProvider(ctx, selected.revision, cmd)
		if selected.failure != nil {
			if selected.failure.Code != seam.CodeConfigStale || a.readAdmissionConfig == nil {
				return selected
			}
			if !a.readLatestAdmission(ctx, &selected, seen) {
				return selected
			}
			if !waitRouteRevision(ctx, backoff) {
				setRouteWaitFailure(ctx, &selected)
				return selected
			}
			backoff = nextRouteBackoff(backoff)
			continue
		}
		currentRevision := seam.ConfigRevisionString(strconv.FormatUint(selected.choice.ConfigurationRevision, 10))
		if selected.revision.String() == currentRevision.String() {
			return selected
		}
		if a.readAdmissionConfig != nil {
			if !a.readLatestAdmission(ctx, &selected, seen) {
				if selected.failure == nil {
					typed := runtimeAdmissionFailure("runtime_config_revision_not_converged")
					selected.failure = &typed
				}
				return selected
			}
		} else {
			selected.revision = currentRevision
			if a.readGeneralSettings != nil {
				selected.settings, selected.settingsErr = a.readGeneralSettings(ctx)
			}
		}
		if selected.settingsErr != nil {
			typed := policyUnavailable(selected.settingsErr)
			selected.failure = &typed
			return selected
		}
		if selected.revision.String() == currentRevision.String() {
			// The route lease already belongs to this revision. Keep it while
			// recapturing the settings so dispatch receives its credential and
			// immutable route/model coordinate.
			return selected
		}
		selected.provider.release()
		selected.provider = providerSnapshot{}
		selected.choice = nil
		if !waitRouteRevision(ctx, backoff) {
			setRouteWaitFailure(ctx, &selected)
			return selected
		}
		backoff = nextRouteBackoff(backoff)
	}
}

func (a *Authority) readLatestAdmission(ctx context.Context, selected *currentRouteSelection, seen map[string]struct{}) bool {
	revision, settings, err := a.readAdmissionConfig(ctx)
	if err != nil {
		typed := policyUnavailable(err)
		selected.settingsErr, selected.failure = err, &typed
		return false
	}
	key := revision.String()
	if key == selected.revision.String() {
		if selected.failure == nil {
			typed := runtimeAdmissionFailure("runtime_config_revision_not_converged")
			selected.failure = &typed
		}
		return false
	}
	if _, repeated := seen[key]; repeated {
		typed := runtimeAdmissionFailure("runtime_revision_repeated_without_convergence")
		selected.failure = &typed
		return false
	}
	seen[key] = struct{}{}
	selected.revision, selected.settings, selected.settingsErr = revision, settings, nil
	selected.failure = nil
	return true
}

func waitRouteRevision(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func nextRouteBackoff(current time.Duration) time.Duration {
	if current >= 100*time.Millisecond {
		return current
	}
	return current * 2
}

func setRouteWaitFailure(ctx context.Context, selected *currentRouteSelection) {
	cause := "runtime_admission_cancelled"
	if ctx.Err() == context.DeadlineExceeded {
		cause = "runtime_admission_timeout"
	}
	typed := runtimeAdmissionFailure(cause)
	selected.failure = &typed
}
