package config

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// LocateProfileLedger returns the supplied seed anchored to sourceRoot, the
// legacy profile folder an adoption will copy. There is no ledger to look for:
// the folder's own settings.json is copied with it and read when the copy
// opens. The name stays until callers are cleaned up (wave C).
func LocateProfileLedger(ctx context.Context, sourceRoot string, seed Config) (Config, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Config{}, err
	}
	root, err := filepath.Abs(filepath.Clean(sourceRoot))
	if err != nil {
		return Config{}, err
	}
	rootIdentity, err := filepath.EvalSymlinks(root)
	if err != nil {
		return Config{}, profileLocateError("profile_root_unavailable", "The selected source profile cannot be inspected.", err)
	}
	info, err := os.Stat(rootIdentity)
	if err != nil || !info.IsDir() {
		if err == nil {
			err = errors.New("selected source root is not a directory")
		}
		return Config{}, profileLocateError("profile_root_invalid", "The selected source profile is not a directory.", err)
	}
	seed.DataRoot = root
	seed.BootstrapConfigPath = filepath.Join(root, "gormlin.json")
	slog.Info("source profile located", "module", "config", "source", root)
	return seed, nil
}

func profileLocateError(cause, message string, err error) error {
	typed := seam.TypedError{Code: seam.CodeConfigInvalid, Phase: seam.PhaseValidation, Retryability: seam.RetryReconcileFirst,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "config", Type: cause}}
	if err == nil {
		return typed
	}
	return profileLocateCause{operator: typed, cause: err}
}

type profileLocateCause struct {
	operator seam.TypedError
	cause    error
}

func (e profileLocateCause) Error() string { return e.operator.Error() }

func (e profileLocateCause) Unwrap() []error { return []error{e.operator, e.cause} }
