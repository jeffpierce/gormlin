package provideractivation

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"syscall"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) logProviderFailure(phase string, command ProviderCommand, attempt seam.OpaqueID, err error) {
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
	level := slog.LevelWarn
	if command.QuietRepeat {
		level = slog.LevelDebug
	} else if config.IsProviderBaseMoved(err) && command.rebasable() {
		// Not a failure to act on: applyProviders re-applies the delta next.
		level = slog.LevelInfo
	}
	a.log.Log(context.Background(), level, "provider command failed", "module", "config", "component", "provider-activation",
		"phase", phase, "command_id", boundedDiagnosticID(string(cmd.CommandID)),
		"attempt_id", attempt, "expected_revision", cmd.ExpectedRevision,
		"error_code", code, "cause_type", cause, "effect", "provider command not applied", "errno", diagnosticErrno(err), "failure_id", holdID, "recovery_action", holdAction, "repeat", command.QuietRepeat)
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
