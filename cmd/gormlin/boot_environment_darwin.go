//go:build darwin

package main

import (
	"context"
	"log/slog"
	"sort"

	"github.com/jeffpierce/gormlin/internal/loginenv"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type LoginEnvironmentCapture = loginenv.Capture
type LoginEnvironmentStatus = loginenv.Status

// StartLoginShellEnvironment starts an asynchronous login-shell capture. Its
// initial wait is bounded to 10 seconds; onApplied runs only for a later merge.
func StartLoginShellEnvironment(ctx context.Context, logger *slog.Logger,
	onApplied func(LoginEnvironmentStatus)) *LoginEnvironmentCapture {
	return loginenv.Start(ctx, logger, loginEnvironmentCredentialNames(), onApplied)
}

func loginEnvironmentCredentialNames() []string {
	var names []string
	for _, candidates := range seam.CredentialDiscoveryEnvNames {
		names = append(names, candidates...)
	}
	sort.Strings(names)
	return names
}
