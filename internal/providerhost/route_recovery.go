package providerhost

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/ollamalocal"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

type recoveryAttempt struct {
	done chan struct{}
	err  error
}

type routeRecovery struct {
	mu        sync.Mutex
	ctx       context.Context
	cancel    context.CancelFunc
	resources *Resources
	authority *config.Authority
	log       *slog.Logger
	running   map[string]*recoveryAttempt
	next      map[string]time.Time
	backoff   map[string]time.Duration
	blocked   map[string]recoveryDependency
	invalid   map[string]int
	streaks   map[string]recoveryStreak
	nextID    uint64
	workers   sync.WaitGroup
	done      chan struct{}
	// wake is raised when the runtime republishes its unavailable routes and
	// when a recovery attempt ends (route_recovery_loop.go).
	wake *statewatch.Signal
	sink seam.StateChangeSink // pages that read model lists (ollama_return.go)
	// attempt is one recovery of a route; tests replace it.
	attempt func(ctx context.Context, routeID string, quiet bool) error
}

type recoveryDependency struct {
	path       string
	generation int
	cause      string
	err        error
}

func newRouteRecovery(ctx context.Context, resources *Resources, authority *config.Authority, log *slog.Logger) *routeRecovery {
	r := newRouteRecoveryState(ctx, resources, authority, log)
	go r.loop()
	return r
}

func newRouteRecoveryState(ctx context.Context, resources *Resources, authority *config.Authority, log *slog.Logger) *routeRecovery {
	ctx, cancel := context.WithCancel(ctx)
	r := &routeRecovery{ctx: ctx, cancel: cancel, resources: resources, authority: authority, log: log,
		running: map[string]*recoveryAttempt{}, next: map[string]time.Time{}, backoff: map[string]time.Duration{},
		blocked: map[string]recoveryDependency{}, invalid: map[string]int{}, streaks: map[string]recoveryStreak{},
		done: make(chan struct{}), wake: statewatch.NewSignal()}
	return r
}

// reactivate prepares one route again through the host's normal activation.
func (r *routeRecovery) reactivate(ctx context.Context, routeID string, quiet bool) error {
	if r.attempt != nil {
		return r.attempt(ctx, routeID, quiet)
	}
	return r.resources.reactivateRoutes(ctx, r.authority, []string{routeID}, quiet)
}

func (r *routeRecovery) recover(ctx context.Context, row providerruntime.RouteUnavailable) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	id := string(row.RouteInstanceID)
	r.mu.Lock()
	if row.Cause == "route_settings_invalid" {
		r.invalid[id] = row.Generation
		r.mu.Unlock()
		return routeSettingsValidationFailure(row)
	}
	running := r.running[id]
	blocked := r.blocked[id]
	invalidGeneration, invalid := r.invalid[id]
	if invalid && invalidGeneration != row.Generation {
		delete(r.invalid, id)
		delete(r.next, id)
		delete(r.backoff, id)
		invalid = false
	}
	r.mu.Unlock()
	if running != nil {
		return waitRecovery(ctx, running)
	}
	if invalid {
		return routeSettingsValidationFailure(row)
	}
	if blocked.path != "" && blocked.generation == row.Generation && !r.recoveryDependencyReady(row, blocked.path) {
		r.mu.Lock()
		current, exists := r.blocked[id]
		exists = exists && current.path == blocked.path && current.generation == blocked.generation
		r.mu.Unlock()
		if !exists {
			return waitRecovery(ctx, r.start(row))
		}
		blocked = current
		if blocked.err != nil {
			return blocked.err
		}
		return nativeResourceFailure(blocked.cause)
	}
	a := r.start(row)
	return waitRecovery(ctx, a)
}

func waitRecovery(ctx context.Context, attempt *recoveryAttempt) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-attempt.done:
		return attempt.err
	}
}

func routeSettingsValidationFailure(row providerruntime.RouteUnavailable) error {
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting,
		Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationTransient,
		Message: row.Message, UnderlyingCause: seam.UnderlyingCause{Source: "providerconfig",
			Type: row.Cause, CauseChain: []string{"validation_rule:" + row.ValidationRule}}}
}

func (r *routeRecovery) start(row providerruntime.RouteUnavailable) *recoveryAttempt {
	id := string(row.RouteInstanceID)
	r.mu.Lock()
	defer r.mu.Unlock()
	if a := r.running[id]; a != nil {
		return a
	}
	a := &recoveryAttempt{done: make(chan struct{})}
	if r.ctx.Err() != nil {
		a.err = r.ctx.Err()
		close(a.done)
		return a
	}
	r.running[id] = a
	r.nextID++
	attemptID := r.nextID
	// A retry of the row this route already failed on, already reported.
	quiet := r.repeating(id, row)
	r.workers.Add(1)
	go func() {
		defer r.workers.Done()
		started := time.Now()
		level := slog.LevelInfo
		if quiet {
			level = slog.LevelDebug
		}
		r.log.Log(r.ctx, level, "provider route recovery started", "module", "providerhost", "route_instance_id", id,
			"route_type_id", row.RouteTypeID, "generation", row.Generation, "command_id", row.CommandID,
			"recovery_attempt_id", attemptID, "account_id", row.AccountID, "cause", row.Cause, "repeat", quiet)
		// Each attempt is one try: this loop tries the route again until it
		// recovers (parked after the retry bound, still retried), so a failure
		// under it is INFO, not ERROR, and these lines name it (diag.WithRetry).
		tryCtx, try := diag.WithRetry(r.ctx)
		a.err = r.reactivate(tryCtx, id, quiet)
		try.Done()
		cause := startupCause(a.err)
		dependencyPath := ""
		if cause == "binary_unavailable" && row.RouteTypeID == "RT-OPENAI-SUBSCRIPTION-APPSERVER" {
			dependencyPath = r.savedExecutable(id, string(row.AccountID), string(row.RouteTypeID))
		}
		var typed seam.TypedError
		if cause != row.Cause && (cause == ollamalocal.Cause || row.Cause == ollamalocal.Cause) && errors.As(a.err, &typed) {
			// The row tells the person to start Ollama: keep it true.
			r.resources.Runtime.UpdateUnavailable(row, cause, typed.Message)
		}
		var note recoveryNote
		r.mu.Lock()
		delete(r.running, id)
		priorFailures, first, waited := r.streaks[id].failures, r.streaks[id].first, r.blocked[id].path
		if a.err == nil {
			delete(r.next, id)
			delete(r.backoff, id)
			delete(r.blocked, id)
			delete(r.invalid, id)
			delete(r.streaks, id)
		} else {
			note = r.recordRecoveryFailure(id, row, cause, dependencyPath, a.err, diag.Failure("failure", try, a.err))
		}
		close(a.done)
		r.mu.Unlock()
		r.wake.Raise()
		if a.err != nil {
			r.logRecoveryFailure(id, row, attemptID, cause, time.Since(started), note)
		} else {
			r.logRecovered(id, row, attemptID, time.Since(started), priorFailures, first, waited, try)
		}
	}()
	return a
}

func (r *routeRecovery) savedExecutable(routeID, accountID, routeType string) string {
	if r == nil || r.authority == nil {
		return ""
	}
	snapshot, err := r.authority.Read(r.ctx)
	if err != nil || snapshot.Config.Providers == nil {
		return ""
	}
	for _, route := range snapshot.Config.Providers.Desired.Routes {
		if route.ID == routeID && route.AccountID == accountID && route.TypeID == routeType {
			installation, decodeErr := decodeProcessInstallation(route.TypeID, route.Settings)
			if decodeErr == nil {
				return installation.Path
			}
		}
	}
	return ""
}

func (r *routeRecovery) recoveryDependencyReady(row providerruntime.RouteUnavailable, priorPath string) bool {
	path := r.savedExecutable(string(row.RouteInstanceID), string(row.AccountID), string(row.RouteTypeID))
	if path == "" {
		return false
	}
	if filepath.Clean(path) != filepath.Clean(priorPath) {
		// An explicit route edit creates a new saved choice. Re-run normal
		// preparation against that current config revision.
		return true
	}
	for _, route := range r.currentRecoveryRoutes() {
		if route.ID == string(row.RouteInstanceID) && route.AccountID == string(row.AccountID) && route.TypeID == string(row.RouteTypeID) {
			installation, err := decodeProcessInstallation(route.TypeID, route.Settings)
			return err == nil && resolveCodexInstallation(installation, r.log, "route-recovery-dependency").Path != ""
		}
	}
	return false
}

func (r *routeRecovery) close(ctx context.Context) error {
	r.cancel()
	select {
	case <-r.done:
	case <-ctx.Done():
		return ctx.Err()
	}
	done := make(chan struct{})
	go func() { r.workers.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
