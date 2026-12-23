package main

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/agentlifecycle"
	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/dag"
	goalstore "github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/plan"
	"github.com/jeffpierce/gormlin/internal/requesttargets"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/sso"
	"github.com/jeffpierce/gormlin/internal/usagevaluation"
)

type normalCompositionStep struct {
	name string
	run  func(context.Context) error
}

// finalizeMu protects this cursor and every partially constructed owner. The
// window retains normal before running the first step, including on failure.
// Only successful steps advance; cancellation never destroys a completed step.
type normalComposition struct {
	w               *windowStartup
	d               windowDeps
	normal          *windowNormal
	steps           []normalCompositionStep
	next            int
	attempt         uint64
	stage           string
	err             error
	usageMetadata   map[seam.OpaqueID]seam.UsageBindingMetadata
	preferences     conversationModelPreferences
	targets         *requesttargets.Authority
	alertsAuthority *alerts.Authority
	toastDelivery   *alertDeliveries
	goalAuthority   *goalstore.Store
	economics       goalEconomics
	valuator        *usagevaluation.Evaluator
	palaceSide      palaceComposition
	globalWork      seam.GlobalWorkReader
	catalog         message.Catalog
	adapters        map[seam.OpaqueID]seam.ProviderAdapter
	resolvers       map[seam.OpaqueID]seam.CredentialResolver
	questions       *askuser.Service
	planService     *plan.Service
	pools           *routing.Pools
	identity        *sso.Authority
	agentLifecycle  *agentlifecycle.Service
	dagStore        *dag.Store
	dagKind         *joblifecycle.KindRegistration
	producerFactory workProducerFactory
	review          reviewComposition
	heartbeatStore  *heartbeat.Store
	jobResults      seam.JobResultOutbox
	jobPublisher    seam.JobResultPublisher
}

func (c *normalComposition) resume(ctx context.Context) error {
	c.attempt++
	attemptStart := time.Now()
	for c.next < len(c.steps) {
		step := c.steps[c.next]
		c.stage = step.name
		if err := c.w.compositionAdmission(ctx); err != nil {
			c.err = err
			return err
		}
		stepStart := time.Now()
		if err := step.run(ctx); err != nil {
			c.err = fmt.Errorf("normal composition %s: %w", step.name, err)
			c.w.log.Warn("window composition retained", "module", "cli", "receipt", true,
				"stage", step.name, "attempt", c.attempt, "completed_stages", c.next,
				"elapsed_ms", time.Since(stepStart).Milliseconds(), "attempt_elapsed_ms", time.Since(attemptStart).Milliseconds(),
				"cause", err, "effect", "same_partial_graph_retained_for_retry_or_shutdown")
			return c.err
		}
		c.next++
		c.err = nil
		c.w.log.Info("window composition stage complete", "module", "cli", "receipt", true,
			"stage", step.name, "attempt", c.attempt, "completed_stages", c.next,
			"elapsed_ms", time.Since(stepStart).Milliseconds(),
			"elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
	}
	c.stage = "provider_readback"
	c.w.log.Info("window composition steps complete", "module", "cli", "receipt", true,
		"attempt", c.attempt, "stages", len(c.steps), "total_ms", time.Since(attemptStart).Milliseconds(),
		"elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
	return nil
}

func (w *windowStartup) compositionAdmission(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w.mu.RLock()
	closing := w.closing
	w.mu.RUnlock()
	if closing {
		return fmt.Errorf("normal composition paused for window close")
	}
	return w.ctx.Err()
}

func (w *windowStartup) normalCompositionStage() string {
	w.finalizeMu.Lock()
	defer w.finalizeMu.Unlock()
	if w.composition != nil && w.composition.stage != "" {
		if w.composition.stage == "browser" && w.composition.normal.browser != nil {
			return "browser_" + w.composition.normal.browser.startupStage()
		}
		return w.composition.stage
	}
	return "workspace"
}

func (w *windowStartup) beginCompositionAttempt(parent context.Context) (context.Context, context.CancelFunc, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closing {
		return nil, nil, fmt.Errorf("normal composition paused for window close")
	}
	ctx, cancel := context.WithCancel(parent)
	w.compositionCancel = cancel
	return ctx, func() {
		cancel()
		w.mu.Lock()
		w.compositionCancel = nil
		w.mu.Unlock()
	}, nil
}

// closeNative cancels the waiter before joining finalizeMu. Lifetime-owned
// effects, observers and their retained tickets survive until native retirement.
func (w *windowStartup) cancelNormalComposition() {
	w.mu.RLock()
	cancel := w.compositionCancel
	w.mu.RUnlock()
	if cancel != nil {
		cancel()
	}
}
