package providerhost

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"os"
	"strings"
	"syscall"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type startupFailure struct {
	typed seam.TypedError
	err   error
}

func (e *startupFailure) Error() string   { return e.typed.Error() }
func (e *startupFailure) Unwrap() []error { return []error{e.typed, e.err} }

func startupError(code seam.Code, cause, message string) error {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetrySafeAfterBackoff,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "providerhost.startup", Type: sanitizeCause(cause)}}
}
func startupWrap(code seam.Code, cause string, err error) error {
	typed := startupError(code, cause, "Startup could not complete ("+sanitizeCause(cause)+"). Retrying automatically.").(seam.TypedError)
	return &startupFailure{typed, err}
}
func startupMap(err error, fallback string) error {
	if err == nil {
		return nil
	}
	cause := startupCause(err)
	if cause == "startup_operation_failed" {
		cause = sanitizeCause(fallback)
	}
	code := seam.CodePolicyUnavailable
	var typed seam.TypedError
	if errors.As(err, &typed) {
		code = typed.Code
	}
	return startupWrap(code, cause, err)
}
func startupCause(err error) string {
	if err == nil {
		return ""
	}
	var typed seam.TypedError
	var runtimeErr *providerruntime.Error
	switch {
	case errors.As(err, &typed):
		return sanitizeCause(typed.UnderlyingCause.Type)
	case errors.As(err, &runtimeErr):
		if runtimeErr.Cause != "" {
			return sanitizeCause(runtimeErr.Cause)
		}
		return sanitizeCause(strings.ToLower(strings.ReplaceAll(runtimeErr.Code, "-", "_")))
	case errors.Is(err, context.Canceled):
		return "startup_cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "startup_deadline"
	case errors.Is(err, os.ErrPermission):
		return "permission_denied"
	case errors.Is(err, os.ErrNotExist):
		return "file_missing"
	default:
		return "startup_operation_failed"
	}
}
func sanitizeCause(cause string) string {
	if cause == "" || len(cause) > 96 {
		return "startup_operation_failed"
	}
	for _, c := range cause {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return "startup_operation_failed"
		}
	}
	return cause
}
func startupErrno(err error) int {
	var errno syscall.Errno
	_ = errors.As(err, &errno)
	return int(errno)
}
func contextErr(ctx context.Context) error {
	if ctx == nil {
		return startupError(seam.CodePolicyUnavailable, "context_invalid", "Startup context is unavailable.")
	}
	return ctx.Err()
}
func validEndpoint(e seam.SurfaceEndpoint) bool {
	return boundedID(e.EndpointID) && boundedID(e.HostID) && boundedID(e.PrincipalID) && e.Generation > 0 && e.Generation <= math.MaxInt32
}
func boundedID(id seam.OpaqueID) bool { return len(string(id)) > 0 && len(string(id)) <= 256 }

func verifyPublished(ctx context.Context, authority *config.Authority, runtime *providerruntime.Registry, initial config.Snapshot, receipt config.ProviderCommandReceipt) (config.Snapshot, error) {
	final, err := authority.Read(ctx)
	if err != nil {
		return config.Snapshot{}, startupWrap(seam.CodePolicyUnavailable, "provider_readback_failed", err)
	}
	live := runtime.Diagnostics()
	if live.Closed || live.ActiveRevision == 0 || final.Config.Providers == nil {
		return config.Snapshot{}, startupError(seam.CodeRouteUnavailable, "provider_publication_unavailable", "Provider state has not published yet.")
	}
	if receipt.Outcome != "applied" || receipt.ExpectedRevision != initial.Revision || receipt.PriorRevision != initial.Revision || receipt.ResultingRevision != initial.Revision+1 {
		slog.Warn("provider receipt observation differs", "module", "providerhost", "command_id", receipt.CommandID, "outcome", receipt.Outcome,
			"expected_revision", initial.Revision, "prior_revision", receipt.PriorRevision, "resulting_revision", receipt.ResultingRevision)
	}
	logStartupReadback(slog.Default(), receipt.ResultingRevision, final.Revision, live.ActiveRevision)
	return final, nil
}
func logStartupReadback(log *slog.Logger, expected, actual, runtime uint64) {
	if actual != expected || runtime != actual {
		log.Warn("provider readback mismatch", "module", "config", "expected_revision", expected, "actual_revision", actual, "runtime_revision", runtime)
	}
}
func isUnknownProvider(err error) bool {
	switch startupCause(err) {
	case "provider_commit_unknown", "provider_replacement_commit_uncertain", "err_runtime_commit_unknown", "err_runtime_uncertain":
		return true
	}
	return false
}
