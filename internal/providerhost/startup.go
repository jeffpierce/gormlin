package providerhost

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// StartupSession observes automatic startup work. It owns no operator repair
// action, qualification hold or retry limit. The outer host owns backoff/reopen.
type StartupSession struct {
	mu               sync.Mutex
	authority        *config.Authority
	resources        *Resources
	endpoint         seam.SurfaceEndpoint
	log              *slog.Logger
	status           seam.StartupStatus
	operation        chan struct{}
	ctx              context.Context
	cancel           context.CancelFunc
	adoptionRunning  bool
	closeOnce        sync.Once
	controlInstalled bool
}

func NewStartupSession(authority *config.Authority, resources *Resources, endpoint seam.SurfaceEndpoint, log *slog.Logger) (*StartupSession, error) {
	if authority == nil {
		return nil, startupError(seam.CodePolicyUnavailable, "authority_missing", "Startup configuration is unavailable.")
	}
	return newStartupSession(authority, resources, endpoint, log), nil
}

func newStartupSession(authority *config.Authority, resources *Resources, endpoint seam.SurfaceEndpoint, log *slog.Logger) *StartupSession {
	if log == nil {
		log = slog.Default()
	}
	lifetime, cancel := context.WithCancel(context.Background())
	return &StartupSession{authority: authority, resources: resources, endpoint: endpoint, log: log,
		status:    seam.StartupStatus{StartupID: seam.NewOpaqueID(), Phase: "starting", Stage: "providers", Message: "Starting Gormlin…"},
		operation: make(chan struct{}, 1), ctx: lifetime, cancel: cancel}
}

// AttachResources preserves the session identity while the outer host retries
// provider open. The caller owns resource close; a live graph is not replaced.
func (s *StartupSession) AttachResources(ctx context.Context, resources *Resources) error {
	if s == nil {
		return startupError(seam.CodePolicyUnavailable, "session_missing", "Startup is unavailable.")
	}
	if resources == nil {
		return startupError(seam.CodePolicyUnavailable, "provider_resources_unavailable", "Provider startup resources are unavailable.")
	}
	if err := s.take(ctx); err != nil {
		return err
	}
	defer func() { <-s.operation }()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.resources != nil && s.resources != resources {
		return startupError(seam.CodePolicyUnavailable, "provider_resource_identity_conflict", "The startup session already owns a provider resource graph.")
	}
	s.resources = resources
	return nil
}

func (s *StartupSession) Bootstrap(ctx context.Context, options BootstrapOptions) (config.Snapshot, error) {
	if s == nil {
		return config.Snapshot{}, startupError(seam.CodePolicyUnavailable, "session_missing", "Startup is unavailable.")
	}
	if err := s.take(ctx); err != nil {
		return config.Snapshot{}, err
	}
	defer func() { <-s.operation }()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	defer cancel()
	status := s.Status()
	s.NoteStarting("providers", nil, status.Attempt+1, time.Time{})
	snapshot, err := s.bootstrapAttempt(ctx, options)
	if err != nil {
		// The caller that retries this attempt writes its one failure line
		// (the window loop's NoteStarting, the headless loop's retry line).
		return config.Snapshot{}, err
	}
	s.mu.Lock()
	if s.status.Phase != "closed" {
		s.status.ConfigRevision = snapshot.Revision
		s.status.Cause = ""
		s.status.Stage = "workspace"
		s.status.Message = "Finishing workspace setup…"
	}
	s.mu.Unlock()
	s.startLegacyAdoption()
	return snapshot, nil
}

func (s *StartupSession) MarkReady(ctx context.Context) error {
	if s == nil {
		return startupError(seam.CodePolicyUnavailable, "session_missing", "Startup is unavailable.")
	}
	if err := s.take(ctx); err != nil {
		return err
	}
	defer func() { <-s.operation }()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	defer cancel()
	if s.resources == nil || s.resources.Runtime == nil || s.resources.Activation == nil {
		return startupError(seam.CodePolicyUnavailable, "provider_resources_unavailable", "Provider startup resources are unavailable.")
	}
	snapshot, err := s.authority.Read(ctx)
	if err != nil {
		return startupWrap(seam.CodePolicyUnavailable, "startup_read_failed", err)
	}
	live := s.resources.Runtime.Diagnostics()
	if live.Closed || live.ActiveRevision == 0 || snapshot.Config.Providers == nil {
		return startupError(seam.CodeRouteUnavailable, "provider_publication_unavailable", "Provider state has not published yet.")
	}
	s.mu.Lock()
	installed := s.controlInstalled
	s.mu.Unlock()
	if !installed {
		return startupError(seam.CodePolicyUnavailable, "control_not_installed", "Provider configuration control is not installed yet.")
	}
	logStartupReadback(s.log, snapshot.Revision, snapshot.Revision, live.ActiveRevision)
	s.mu.Lock()
	if s.status.Phase != "closed" {
		s.status.Phase = "ready"
		s.status.Stage = ""
		s.status.Cause = ""
		s.status.Message = ""
		s.status.NextRetryAt = time.Time{}
		s.status.ConfigRevision = snapshot.Revision
	}
	s.mu.Unlock()
	return nil
}

func (s *StartupSession) Status() seam.StartupStatus {
	if s == nil {
		return seam.StartupStatus{Phase: "starting", Stage: "providers", Cause: "session_missing", Message: "Starting Gormlin…"}
	}
	s.mu.Lock()
	status := s.status
	s.mu.Unlock()
	if s.authority != nil {
		status.ConfigRevision = s.authority.Current().Revision
	}
	return status
}

func (s *StartupSession) NoteStarting(stage string, err error, attempt int, nextRetryAt time.Time) {
	if s == nil {
		return
	}
	stage = sanitizeCause(stage)
	cause, message := "", "Starting Gormlin: "+stage+"…"
	if err != nil {
		cause = startupCause(err)
		message = stage + " could not finish (" + cause + "). Retrying automatically."
	}
	s.mu.Lock()
	if s.status.Phase == "closed" {
		s.mu.Unlock()
		return
	}
	s.status.Phase = "starting"
	s.status.Stage = stage
	s.status.Cause = cause
	s.status.Message = message
	s.status.Attempt = attempt
	s.status.NextRetryAt = nextRetryAt
	status := s.status
	s.mu.Unlock()
	if err != nil {
		// The outer host retries the stage (cmd/gormlin startAutomaticStartup),
		// so a failed attempt is one INFO line with its cause (error: the whole
		// text, what it wraps included), written at every level; that loop
		// writes the one WARN when the failure persists and names the first
		// failure when it recovers.
		diag.LogRetried(s.log, "startup stage failed", "effect", "provider startup stage did not finish; it is retried and providers stay unavailable until it does", "module", "providerhost", "startup_id", status.StartupID,
			"command_id", status.CommandID, "configuration_revision", status.ConfigRevision, "stage", stage, "attempt", attempt,
			"cause", cause, "errno", startupErrno(err), "error", diag.ErrorText(err), "next_retry_at", nextRetryAt)
	}
}

func (s *StartupSession) Close() error {
	if s == nil {
		return nil
	}
	s.closeOnce.Do(s.cancel)
	s.mu.Lock()
	s.status.Phase = "closed"
	s.status.Stage = ""
	s.status.Cause = "startup_closed"
	s.status.Message = ""
	s.status.NextRetryAt = time.Time{}
	s.mu.Unlock()
	return nil
}

func (s *StartupSession) take(ctx context.Context) error {
	if err := contextErr(ctx); err != nil {
		return err
	}
	select {
	case <-s.ctx.Done():
		return startupError(seam.CodeCancelled, "startup_closed", "Startup was closed.")
	case <-ctx.Done():
		return ctx.Err()
	case s.operation <- struct{}{}:
	}
	select {
	case <-s.ctx.Done():
		<-s.operation
		return startupError(seam.CodeCancelled, "startup_closed", "Startup was closed.")
	default:
		return nil
	}
}

func (s *StartupSession) installControl() error {
	if err := s.resources.InstallControlOnce(); err != nil {
		return startupMap(err, "control_install_failed")
	}
	s.mu.Lock()
	s.controlInstalled = true
	s.mu.Unlock()
	return nil
}
