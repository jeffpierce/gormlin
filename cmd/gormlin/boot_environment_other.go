//go:build !darwin

package main

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/loginenv"
)

type LoginEnvironmentCapture = loginenv.Capture
type LoginEnvironmentStatus = loginenv.Status

func StartLoginShellEnvironment(ctx context.Context, logger *slog.Logger,
	_ func(LoginEnvironmentStatus)) *LoginEnvironmentCapture {
	return loginenv.Start(ctx, logger, nil, nil)
}
