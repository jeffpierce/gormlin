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

	mu     sync.Mutex
	leases map[seam.OpaqueID]*headlessLease
}

type headlessLease struct {
	surface *headlessSurface
	family  *browsertools.Family
}

func newHeadlessBrowsers(host *cef.Host, wiring *browserWiring, store *objects.Store, log *slog.Logger) *headlessBrowsers {
	return &headlessBrowsers{host: host, wiring: wiring, objects: store, log: log, leases: map[seam.OpaqueID]*headlessLease{}}
}

// Dispatch runs one browser call on the calling operation's invisible browser,
// opening it on the operation's first call.
func (p *headlessBrowsers) Dispatch(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
	lease, err := p.lease(ctx)
	if err != nil {
		return tools.ToolResult{}, err
	}
	return lease.family.Dispatch(ctx, call)
}

func (p *headlessBrowsers) lease(ctx context.Context) (*headlessLease, error) {
	execution := tools.ExecutionContextFrom(ctx)
	if execution.OperationID == "" || execution.OperationDone == nil {
		return nil, errors.New("headless browser: the call carries no operation identity or lifetime, so its browser could not be released")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if lease, ok := p.leases[execution.OperationID]; ok {
		return lease, nil
	}
	if len(p.leases) >= headlessMaxBrowsers {
		p.log.Info("headless browser pool full", "module", "browser", "receipt", true,
			"operation_id", execution.OperationID, "open", len(p.leases), "limit", headlessMaxBrowsers)
		return nil, fmt.Errorf("headless browser: %d agent browsers are already open; retry when another agent run ends", len(p.leases))
	}
	started := time.Now()
	session, err := p.host.OpenAgentBrowser(ctx, "about:blank")
	if err != nil {
		p.log.Warn("headless browser open failed", "effect", "agent_browser_not_opened", "module", "browser", "receipt", true,
			"operation_id", execution.OperationID, "cause", err)
		return nil, fmt.Errorf("headless browser: open: %w", err)
	}
	surface := newHeadlessSurface(session, execution.OperationID, p.log)
	family := &browsertools.Family{
		AdmitMutation: func(ctx context.Context, _ string) (context.Context, error) { return ctx, surface.alive() },
		Navigation:    p.wiring.headlessNavigation(surface),
		NewTab:        surface.newTab,
		Host:          surface,
		DOM:           headlessDOM{surface: surface},
		Objects:       p.objects,
		Policy:        tools.TierPolicy{},
	}
	lease := &headlessLease{surface: surface, family: family}
	p.leases[execution.OperationID] = lease
	p.log.Info("headless browser leased", "module", "browser", "receipt", true,
		"operation_id", execution.OperationID, "handle", session.Handle(), "open", len(p.leases),
		"origin_kind", execution.AcceptedOrigin.Work.OriginKind, "elapsed_ms", time.Since(started).Milliseconds())
	go p.release(execution.OperationID, execution.OperationDone, lease)
	return lease, nil
}

// release closes the browser when its operation ends.
func (p *headlessBrowsers) release(operation seam.OpaqueID, done <-chan struct{}, lease *headlessLease) {
	<-done
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := lease.surface.session.Close(ctx)
	p.mu.Lock()
	delete(p.leases, operation)
	open := len(p.leases)
	p.mu.Unlock()
	if err != nil {
		p.log.Warn("headless browser close not confirmed", "effect", "agent_browser_may_stay_open", "module", "browser", "receipt", true,
			"operation_id", operation, "handle", lease.surface.session.Handle(), "cause", err)
		return
	}
	p.log.Info("headless browser released", "module", "browser", "receipt", true,
		"operation_id", operation, "handle", lease.surface.session.Handle(), "open", open)
}
