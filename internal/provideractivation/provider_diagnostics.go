package provideractivation

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"syscall"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// logProviderFailure writes one failed command. Inside a try its owner makes
// again (route recovery, an automatic activation: diag.Retrying) it is INFO
// with will_retry, written at every level (diag.LogRetried), and names the
// last failure under the try; the owner writes the WARN when it gives up. A route whose settings are invalid
// is not retried, so that failure stays a WARN.
func (a *Authority) logProviderFailure(ctx context.Context, phase string, command ProviderCommand, attempt seam.OpaqueID, err error) {
	cmd := command.Config
	cause := routeFailureCause(err)
	code := ""
	var typed seam.TypedError
	if errors.As(err, &typed) {
		cause, code = boundedDiagnosticID(typed.UnderlyingCause.Type), string(typed.Code)
	}
	var runtimeErr *providerruntime.Error
	if errors.As(err, &runtimeErr) {
		// Runtime codes identify the rejecting guard without exposing arbitrary
		// dependency messages, account replies, or credential material.
		code = boundedDiagnosticID(runtimeErr.Code)
	}
	// Existing credential failures carry fixed classification/action identifiers.
	// Preserve those useful causes without introducing host hold state.
	holdID, holdAction := "", ""
	var authority *credentialauthority.AuthorityError
	if errors.As(err, &authority) && authority != nil && authority.HoldInfo != nil {
		holdID, holdAction = boundedDiagnosticID(authority.HoldInfo.ID), boundedDiagnosticID(authority.HoldInfo.Action)
	}
	args := []any{"module", "config", "component", "provider-activation",
		"phase", phase, "command_id", boundedDiagnosticID(string(cmd.CommandID)),
		"attempt_id", attempt, "expected_revision", cmd.ExpectedRevision,
		"error_code", code, "cause_type", cause, "effect", "provider command not applied", "errno", diagnosticErrno(err), "failure_id", holdID, "recovery_action", holdAction, "repeat", command.QuietRepeat}
	level := slog.LevelWarn
	switch {
	case command.QuietRepeat:
		level = slog.LevelDebug
	case config.IsProviderBaseMoved(err) && command.rebasable():
		// Not a failure to act on: applyProviders re-applies the delta next.
		level = slog.LevelInfo
	case diag.Retrying(ctx) && cause != "route_settings_invalid":
		diag.LogRetried(a.log, "provider command failed", append(args, diag.Failure("failure", diag.RetryScopeFrom(ctx), nil))...)
		return
	}
	a.log.Log(context.Background(), level, "provider command failed", args...)
}

func boundedDiagnosticID(value string) string {
	if len(value) > 256 || strings.ContainsAny(value, "\x00\r\n") {
		return "<redacted>"
	}
	return value
}

func diagnosticErrno(err error) int {
	var errno syscall.Errno
	_ = errors.As(err, &errno)
	return int(errno)
}
