package provideractivation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/ollamalocal"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// UnavailableRoute chooses operator text from classified causes, never arbitrary
// dependency messages, private locators, stderr, credentials or provider bodies.
func UnavailableRoute(route providerconfig.Route, stage string, err error, command seam.OpaqueID, generation int) providerruntime.RouteUnavailable {
	cause := routeFailureCause(err)
	validationRule := routeValidationRule(err)
	message := "The selected provider route is unavailable (" + cause + "). It will retry automatically."
	if cause == "route_settings_invalid" {
		message = "The selected provider route settings are invalid (" + validationRule + "). Update this route's settings to restore it."
	}
	var homeFailure seam.TypedError
	if errors.As(err, &homeFailure) && homeFailure.UnderlyingCause.Source == "provider.codex.managedhome" {
		message = "The managed Codex home could not be prepared (" + cause + "). No provider process was started by this preparation."
		if cause == "home_storage_changed" {
			message = "The managed Codex home changed after preparation. Reprepare the same account's route or reopen its exact retained history before retrying; this operation was not redirected or started."
		} else if homeFailure.Retryability == seam.RetrySafeAfterBackoff {
			message += " It will be checked again; existing home data is preserved."
		} else {
			message += " Resolve the reported home contents, identity, path, or ownership problem before retry can succeed. Gormlin will not replace or delete the preserved data."
		}
	}
	switch cause {
	case ollamalocal.Cause:
		message = ollamalocal.Message
	case "binary_unavailable":
		message = "The Codex executable was not found (binary_unavailable)."
	case "environment_incomplete":
		message = "The Codex child environment could not be prepared (environment_incomplete)."
	case "credential_absent", "credential_unavailable", "credential_snapshot_unavailable", "route_credential_missing":
		message = "The selected account's credential is unavailable (" + cause + ")."
	case "permission_denied":
		message = "The selected sign-in source could not be read (permission_denied)."
	case "file_missing":
		message = "The selected sign-in file was not found (file_missing)."
	case "route_policy_unresolved":
		message = "The selected route's payer or execution mode could not be resolved."
	case "credential_class_mismatch":
		message = "The credential does not match the selected provider route's billing class."
	}
	return providerruntime.RouteUnavailable{RouteInstanceID: seam.OpaqueID(route.ID), AccountID: seam.OpaqueID(route.AccountID),
		RouteTypeID: seam.OpaqueID(route.TypeID), Generation: generation, Stage: stage, Cause: cause,
		ValidationRule: validationRule, Message: message, CommandID: command, ObservedAt: time.Now().UTC()}
}

func routeValidationRule(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Source == "providerconfig" &&
		typed.UnderlyingCause.Type == "route_settings_invalid" {
		for _, item := range typed.UnderlyingCause.CauseChain {
			const prefix = "validation_rule:"
			if strings.HasPrefix(item, prefix) {
				return strings.TrimPrefix(item, prefix)
			}
		}
	}
	return ""
}

func routeFailureCause(err error) string {
	cause := "route_preparation_failed"
	var typed seam.TypedError
	var runtimeErr *providerruntime.Error
	switch {
	case errors.As(err, &typed):
		cause = typed.UnderlyingCause.Type
	case errors.As(err, &runtimeErr):
		cause = runtimeErr.Cause
		if cause == "" {
			cause = strings.ToLower(strings.ReplaceAll(runtimeErr.Code, "-", "_"))
		}
	case errors.Is(err, os.ErrNotExist):
		cause = "file_missing"
	case errors.Is(err, os.ErrPermission):
		cause = "permission_denied"
	case errors.Is(err, context.DeadlineExceeded):
		cause = "route_preparation_timeout"
	case errors.Is(err, context.Canceled):
		cause = "route_preparation_cancelled"
	}
	if !boundedRouteCause(cause) {
		return "route_preparation_failed"
	}
	return cause
}

func boundedRouteCause(cause string) bool {
	if cause == "" || len(cause) > 96 {
		return false
	}
	for _, c := range cause {
		if c != '_' && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// The outer error is safe to print and still carries the actual typed/OS cause
// through Unwrap. Stage is an internal preparation observation, not wire state.
type providerRouteFailure struct {
	Stage string
	Typed seam.TypedError
	err   error
}

func (e *providerRouteFailure) Error() string   { return e.Typed.Error() }
func (e *providerRouteFailure) Unwrap() []error { return []error{e.Typed, e.err} }

func routeFailure(row providerruntime.RouteUnavailable, err error) error {
	typed := seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting,
		Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, UnderlyingCause: seam.UnderlyingCause{Source: "provider-activation"}}
	var original seam.TypedError
	if errors.As(err, &original) {
		typed = original
	}
	typed.Message, typed.UnderlyingCause.Type, typed.UnderlyingCause.Message = row.Message, row.Cause, ""
	return &providerRouteFailure{Stage: row.Stage, Typed: typed, err: err}
}

func (a *Authority) excludeProviderRoute(p *providerPreparation, route providerconfig.Route, stage string, err error) error {
	generation := 0
	if p.next.Config.Providers != nil {
		generation = p.next.Config.Providers.RouteGenerations[route.ID]
	}
	row := UnavailableRoute(route, stage, err, p.command.Config.CommandID, generation)
	target := providerRouteTarget(p.command, route.ID)
	// An exclusion the runtime already records, or a recovery retry of its own
	// reported failure, is an unchanged state: DEBUG, not a WARN per command.
	repeat := a.alreadyUnavailable(row) || target && p.command.QuietRepeat
	message, level := "provider route excluded from publication", slog.LevelWarn
	if target {
		message = "provider command failed on target route"
	}
	args := []any{"module", "config", "component", "provider-activation",
		"command_id", row.CommandID, "attempt_id", p.attempt, "route_instance_id", row.RouteInstanceID,
		"account_id", row.AccountID, "route_type_id", row.RouteTypeID, "stage", stage, "cause", row.Cause,
		"errno", diagnosticErrno(err), "error_type", fmt.Sprintf("%T", err), "target", target, "repeat", repeat, "effect", "route unavailable until its cause is fixed"}
	switch {
	case repeat:
		a.log.Log(context.Background(), slog.LevelDebug, message, args...)
	case p.retry != nil && row.Cause != "route_settings_invalid":
		// Prepared inside a try (route recovery, an automatic activation): route
		// recovery tries this route again, all but one whose settings are
		// invalid, and writes the WARN when it reaches its retry bound. This
		// line is INFO with its failure, written at every level.
		diag.LogRetried(a.log, message, append(args, diag.Failure("failure", p.retry, nil))...)
	default:
		a.log.Log(context.Background(), level, message, args...)
	}
	if target {
		return routeFailure(row, err)
	}
	if p.command.Excluded == nil {
		p.command.Excluded = map[string]providerruntime.RouteUnavailable{}
	}
	p.command.Excluded[route.ID] = row
	// These are private command copies. Durable desired and credential grants are
	// untouched; only checks for resources that will actually publish are removed.
	delete(p.command.RouteGrantRevisions, route.ID)
	for _, binding := range p.command.Config.Desired.Bindings {
		if binding.RouteID == route.ID {
			delete(p.command.GrantRevisions, binding.ID)
		}
	}
	return nil
}

// alreadyUnavailable reports whether the active runtime already records this
// route unavailable at the same stage for the same cause.
func (a *Authority) alreadyUnavailable(row providerruntime.RouteUnavailable) bool {
	if a.runtime == nil {
		return false
	}
	for _, live := range a.runtime.Diagnostics().Unavailable {
		if live.RouteInstanceID == row.RouteInstanceID && live.Stage == row.Stage && live.Cause == row.Cause {
			return true
		}
	}
	return false
}

func (a *Authority) adoptProviderExclusions(p *providerPreparation) error {
	rows := p.command.Excluded
	p.command.Excluded = map[string]providerruntime.RouteUnavailable{}
	ids := make([]string, 0, len(rows))
	for id := range rows {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		route, found := desiredRoute(p.command.Config.Desired, id)
		row := rows[id]
		if !found {
			return failure("excluded_route_missing")
		}
		cause := failure(row.Cause)
		if err := a.excludeProviderRoute(p, route, row.Stage, cause); err != nil {
			return err
		}
	}
	return nil
}

func desiredRoute(d providerconfig.Desired, id string) (providerconfig.Route, bool) {
	for _, route := range d.Routes {
		if route.ID == id {
			return route, true
		}
	}
	return providerconfig.Route{}, false
}
