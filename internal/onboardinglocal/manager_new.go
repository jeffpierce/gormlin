package onboardinglocal

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// newManager allows callers to provide HTTP clients at construction. Nil
// clients select the normal production transports.
func newManager(parent context.Context, readConfig seam.LocalModelConfig, log *slog.Logger, localClient, downloadClient *http.Client) *Manager {
	if log == nil {
		log = slog.Default()
	}
	ctx, stop := context.WithCancel(parent)
	if localClient == nil {
		localClient = &http.Client{Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	if downloadClient == nil {
		downloadClient = &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}
	}
	m := &Manager{ctx: ctx, stop: stop, readConfig: readConfig, log: log,
		client: localClient, downloadClient: downloadClient,
		installer: newPlatformInstaller(), processLauncher: jobprocess.NewWithLogger(log),
		ops: make(map[string]*operation), ownedProcesses: make(map[seam.JobProcess]struct{}),
		pendingProcesses: make(map[seam.JobProcess]struct{}), processOperations: make(map[seam.JobProcess]*operation),
		retainedPaths: make(map[string]*operation), pathCleanup: make(map[string]func() error),
		retainedPathLocks: make(map[string]*retainedPathLocker), wgDone: make(chan struct{})}
	m.ensureStateDelivery()
	return m
}
