package provideractivation

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
	"sync"
	"syscall"
	"time"
)

// One worker drains rejected preparations outside publication/writer gates.
// Resource counts describe outstanding ownership; they never limit preparation.
// Each returned owner is closed once, including partial/error factory results.
func (a *Authority) closePreparedRoutes(owners []providerruntime.ResourceOwner) {
	if len(owners) == 0 {
		return
	}
	a.cleanupMu.Lock()
	a.cleanupQueue = append(a.cleanupQueue, owners...)
	a.signalCleanupLocked()
	a.log.Info("rejected provider resources queued for retirement", "module", "config", "component", "provider-activation", "queue_depth", len(a.cleanupQueue), "resource_count", a.resourceCount.Load())
	if a.cleanupRunning {
		a.cleanupMu.Unlock()
		return
	}
	a.cleanupRunning = true
	a.cleanupMu.Unlock()
	go a.drainPreparedRoutes()
}
func (a *Authority) drainPreparedRoutes() {
	for {
		a.cleanupMu.Lock()
		if len(a.cleanupQueue) == 0 {
			a.cleanupRunning = false
			a.signalCleanupLocked()
			a.cleanupMu.Unlock()
			return
		}
		owner := a.cleanupQueue[0]
		a.cleanupQueue = a.cleanupQueue[1:]
		a.cleanupMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		timer := time.AfterFunc(5*time.Second, func() {
			a.log.Warn("prepared provider resource retirement still pending", "module", "config", "component", "provider-activation", "route_instance_id", owner.Key.RouteInstanceID, "generation", owner.Key.Generation)
		})
		err := closePreparedOwner(ctx, owner)
		timer.Stop()
		cancel()
		if err != nil {
			a.cleanupMu.Lock()
			a.cleanupHeld = append(a.cleanupHeld, owner)
			a.cleanupErr = errors.Join(a.cleanupErr, err)
			a.signalCleanupLocked()
			a.cleanupMu.Unlock()
			a.log.Error("prepared provider resource retirement failed", "module", "config", "component", "provider-activation", "route_instance_id", owner.Key.RouteInstanceID, "generation", owner.Key.Generation, "cause_type", routeFailureCause(err), "errno", closeErrno(err), "resource_count", a.resourceCount.Load())
		}
	}
}
func closePreparedOwner(ctx context.Context, owner providerruntime.ResourceOwner) (err error) {
	defer func() {
		if recover() != nil {
			err = failure("prepared_resource_close_panicked")
		}
	}()
	return owner.Close(ctx)
}

func (a *Authority) ownPreparedRoute(id string, generation int, route PreparedRoute) providerruntime.ResourceOwner {
	owner := providerruntime.ResourceOwner{Key: providerruntime.ResourceKey{RouteInstanceID: seam.OpaqueID(id), Generation: generation}}
	if route.Close == nil {
		if len(route.Adapters) == 0 && route.DiscoverModels == nil && route.AdapterForModel == nil {
			a.resourceCount.Add(-1)
		} else {
			a.cleanupMu.Lock()
			a.cleanupUnowned = append(a.cleanupUnowned, route)
			a.cleanupErr = errors.Join(a.cleanupErr, failure("resource_closer_missing"))
			a.signalCleanupLocked()
			a.cleanupMu.Unlock()
			a.log.Error("prepared provider resource has no closer", "module", "config", "component", "provider-activation",
				"route_instance_id", id, "generation", generation, "cause_type", "resource_closer_missing", "resource_count", a.resourceCount.Load())
		}
		return owner
	}
	var once sync.Once
	var closeErr error
	owner.Close = func(ctx context.Context) error {
		once.Do(func() {
			closeErr = closePreparedOwner(ctx, providerruntime.ResourceOwner{Close: route.Close})
			if closeErr == nil {
				a.resourceCount.Add(-1)
			}
			a.cleanupMu.Lock()
			a.signalCleanupLocked()
			a.cleanupMu.Unlock()
		})
		return closeErr
	}
	return owner
}

func closeErrno(err error) int {
	var errno syscall.Errno
	_ = errors.As(err, &errno)
	return int(errno)
}
