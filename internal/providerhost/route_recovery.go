package providerhost

import (
	"context"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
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
	nextID    uint64
	workers   sync.WaitGroup
	done      chan struct{}
}

type recoveryDependency struct {
	path            string
	generation      int
	cause           string
	lastFailureAt   time.Time
	failureCount    uint64
	coalescedCount  uint64
	lastCoalescedAt time.Time
	err             error
}

func newRouteRecovery(ctx context.Context, resources *Resources, authority *config.Authority, log *slog.Logger) *routeRecovery {
	ctx, cancel := context.WithCancel(ctx)
	r := &routeRecovery{ctx: ctx, cancel: cancel, resources: resources, authority: authority, log: log,
		running: map[string]*recoveryAttempt{}, next: map[string]time.Time{}, backoff: map[string]time.Duration{},
		blocked: map[string]recoveryDependency{}, invalid: map[string]int{}, done: make(chan struct{})}
	go r.loop()
	return r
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
		if exists && current.path == blocked.path && current.generation == blocked.generation {
			current.coalescedCount++
			current.lastCoalescedAt = time.Now().UTC()
			blocked = current
			r.blocked[id] = current
		} else {
			exists = false
		}
		r.mu.Unlock()
		if !exists {
			return waitRecovery(ctx, r.start(row))
		}
		if blocked.coalescedCount == 1 || blocked.coalescedCount&(blocked.coalescedCount-1) == 0 {
			r.log.Info("provider route recovery coalesced", "module", "providerhost",
				"route_instance_id", id, "route_type_id", row.RouteTypeID, "generation", row.Generation,
				"account_id", row.AccountID, "current_cause", blocked.cause,
				"last_failure_at", blocked.lastFailureAt, "failure_count", blocked.failureCount,
				"last_coalesced_at", blocked.lastCoalescedAt, "coalesced_request_count", blocked.coalescedCount,
				"saved_installation", blocked.path)
		}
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
	priorBlocked := r.blocked[id]
	r.nextID++
	attemptID := r.nextID
	r.workers.Add(1)
	go func() {
		defer r.workers.Done()
		started := time.Now()
		r.log.Info("provider route recovery started", "module", "providerhost", "route_instance_id", id,
			"route_type_id", row.RouteTypeID, "generation", row.Generation, "command_id", row.CommandID,
			"recovery_attempt_id", attemptID, "account_id", row.AccountID, "cause", row.Cause)
		a.err = r.resources.reactivateRoutes(r.ctx, r.authority, []string{id})
		cause := startupCause(a.err)
		dependencyPath := ""
		if cause == "binary_unavailable" && row.RouteTypeID == "RT-OPENAI-SUBSCRIPTION-APPSERVER" {
			dependencyPath = r.savedExecutable(id, string(row.AccountID), string(row.RouteTypeID))
		}
		r.mu.Lock()
		delete(r.running, id)
		if a.err == nil {
			delete(r.next, id)
			delete(r.backoff, id)
			delete(r.blocked, id)
			delete(r.invalid, id)
		} else {
			r.recordRecoveryFailure(id, row, cause, dependencyPath, priorBlocked, a.err)
		}
		close(a.done)
		r.mu.Unlock()
		if a.err != nil {
			r.log.Warn("provider route recovery failed", "module", "providerhost", "route_instance_id", id,
				"route_type_id", row.RouteTypeID, "generation", row.Generation, "command_id", row.CommandID,
				"recovery_attempt_id", attemptID, "cause", cause, "elapsed_ms", time.Since(started).Milliseconds())
		} else {
			r.log.Info("provider route recovered", "module", "providerhost", "route_instance_id", id,
				"route_type_id", row.RouteTypeID, "generation", row.Generation, "command_id", row.CommandID,
				"recovery_attempt_id", attemptID, "elapsed_ms", time.Since(started).Milliseconds())
		}
	}()
	return a
}

func (r *routeRecovery) loop() {
	defer close(r.done)
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case now := <-tick.C:
			for _, row := range r.resources.Runtime.Diagnostics().Unavailable {
				r.mu.Lock()
				id := string(row.RouteInstanceID)
				if row.Cause == "route_settings_invalid" {
					r.invalid[id] = row.Generation
					r.mu.Unlock()
					continue
				}
				invalidGeneration, invalid := r.invalid[id]
				if invalid && invalidGeneration != row.Generation {
					delete(r.invalid, id)
					delete(r.next, id)
					delete(r.backoff, id)
					invalid = false
				}
				if invalid {
					r.mu.Unlock()
					continue
				}
				due := !now.Before(r.next[string(row.RouteInstanceID)])
				blocked := r.blocked[string(row.RouteInstanceID)]
				r.mu.Unlock()
				if !due {
					continue
				}
				if blocked.path != "" && blocked.generation == row.Generation {
					ready := r.recoveryDependencyReady(row, blocked.path)
					if !ready {
						r.mu.Lock()
						r.next[string(row.RouteInstanceID)] = now.Add(10 * time.Second)
						r.mu.Unlock()
						continue
					}
				}
				r.start(row)
			}
		}
	}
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
