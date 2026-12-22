package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// headlessMaxBrowsers bounds simultaneous invisible browsers: each is a
// renderer process, and a wide DAG fan-out must not exhaust memory.
const headlessMaxBrowsers = 8

// usesHeadlessBrowser is the visible-profile authority rule. Spawned children
// and DAG workers are admitted as child work origins and browse headless;
// interactive and MCP calls, root runs and wakes have no child origin and use
// the operator's visible browser.
func usesHeadlessBrowser(execution tools.ExecutionContext) bool {
	return execution.AcceptedOrigin != nil && execution.AcceptedOrigin.Work != nil &&
		execution.AcceptedOrigin.Work.OriginKind == "child"
}

// headlessBrowsers leases one invisible browser to each agent operation and
// closes it when the operation ends.
type headlessBrowsers struct {
	host    *cef.Host
	wiring  *browserWiring
	objects *objects.Store
	log     *slog.Logger

	mu      sync.Mutex
	leases  map[seam.OpaqueID]*headlessLease
	workers int
	// closedForRules: operations whose browser closed because site rules came.
	closedForRules map[seam.OpaqueID]bool
	changed        chan struct{}
}

type headlessLease struct {
	surface  *headlessSurface
	family   *browsertools.Family
	creation *cef.AgentCreationTicket
	ready    chan struct{}
	done     <-chan struct{}
	err      error
	agent    string // whose site rules the browser follows
	closing  bool   // protected, like surface/family/err, by headlessBrowsers.mu
}

func newHeadlessBrowsers(host *cef.Host, wiring *browserWiring, store *objects.Store, log *slog.Logger) *headlessBrowsers {
	return &headlessBrowsers{host: host, wiring: wiring, objects: store, log: log, leases: map[seam.OpaqueID]*headlessLease{},
		closedForRules: map[seam.OpaqueID]bool{}, changed: make(chan struct{})}
}

// Dispatch runs one browser call on the calling operation's invisible browser,
// opening it on the operation's first call.
func (p *headlessBrowsers) Dispatch(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
	lease, err := p.lease(ctx)
	if err != nil {
		return tools.ToolResult{}, err
	}
	ctx = cef.WithAdditionalInputGuard(ctx, func() error {
		select {
		case <-lease.done:
			return errors.New("headless browser: owning operation ended before native effect")
		default:
			return nil
		}
	})
	return lease.family.Dispatch(ctx, call)
}

func (p *headlessBrowsers) lease(ctx context.Context) (*headlessLease, error) {
	execution := tools.ExecutionContextFrom(ctx)
	if execution.OperationID == "" || execution.OperationDone == nil {
		return nil, errors.New("headless browser: the call carries no operation identity or lifetime, so its browser could not be released")
	}
	p.mu.Lock()
	if lease, ok := p.leases[execution.OperationID]; ok {
		p.mu.Unlock()
		return p.waitLease(ctx, lease)
	}
	select {
	case <-execution.OperationDone:
		p.mu.Unlock()
		return nil, errors.New("headless browser: the owning operation has ended")
	default:
	}
	if len(p.leases) >= headlessMaxBrowsers {
		retained := len(p.leases)
		p.mu.Unlock()
		p.log.Info("headless browser pool full", "module", "browser", "receipt", true,
			"operation_id", execution.OperationID, "retained", retained, "limit", headlessMaxBrowsers)
		return nil, fmt.Errorf("headless browser: %d browser reservations are still creating, open or closing; retry after one retires", retained)
	}
	started := time.Now()
	lease := &headlessLease{ready: make(chan struct{}), done: execution.OperationDone, agent: browserEgressAgent(ctx)}
	// Reserve before native admission. Every result, including an interrupted
	// first waiter, stays charged to this operation until exact retirement.
	p.leases[execution.OperationID] = lease
	createCtx := cef.WithAdditionalInputGuard(ctx, func() error {
		select {
		case <-lease.done:
			return errors.New("headless browser: owning operation ended before creation")
		default:
			return nil
		}
	})
	lease.creation = p.host.OpenAgentBrowserTicket(createCtx, "about:blank")
	p.workers += 2
	p.mu.Unlock()
	go p.publishLease(execution.OperationID, lease, started)
	go p.release(execution.OperationID, lease)
	return p.waitLease(ctx, lease)
}

func (p *headlessBrowsers) waitLease(ctx context.Context, lease *headlessLease) (*headlessLease, error) {
	select {
	case <-lease.ready:
	case <-lease.done:
		return nil, errors.New("headless browser: the owning operation has ended")
	case <-ctx.Done():
		observed, _ := lease.creation.Observe()
		dispatch, _ := lease.creation.Dispatch().Observe()
		p.log.Info("headless browser creation wait ended", "module", "browser", "receipt", true,
			"browser_key", observed.Key.String(), "effect_started", dispatch.EffectStarted,
			"execution_claimed", dispatch.ExecutionClaimed, "terminal", observed.Terminal,
			"effect", "operation_retains_creation_and_capacity", "cause", ctx.Err())
		return nil, fmt.Errorf("headless browser: creation wait ended; operation retains settlement: %w", ctx.Err())
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-lease.done:
		return nil, errors.New("headless browser: the owning operation has ended")
	default:
	}
	if lease.closing {
		return nil, errors.New("headless browser: the retained browser is closing; call again")
	}
	if lease.err != nil {
		return nil, fmt.Errorf("headless browser: open: %w", lease.err)
	}
	return lease, nil
}
