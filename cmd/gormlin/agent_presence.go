package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// agentPresenceRuntime registers the agents served by this host's common work
// executor. A GUI attachment/selection is never an assignment input.
type agentPresenceRuntime struct {
	configuration *config.Authority
	store         *conversation.Store
	endpoint      seam.SurfaceEndpoint
	log           *slog.Logger
	cancel        context.CancelFunc
	done          chan struct{}
	once          sync.Once
	assignments   map[seam.OpaqueID]*agentPresenceAssignment // loop-owned
	reported      map[seam.OpaqueID]string                   // loop-owned
	mu            sync.RWMutex
	published     map[seam.OpaqueID]seam.AgentPresenceView
}

type agentPresenceAssignment struct {
	route        seam.StandingRoute
	registration *seam.AgentPresenceView
	command      seam.OpaqueID
	action       string
}

func startAgentPresence(lifetime context.Context, configuration *config.Authority, store *conversation.Store, endpoint seam.SurfaceEndpoint, log *slog.Logger) *agentPresenceRuntime {
	ctx, cancel := context.WithCancel(lifetime)
	r := &agentPresenceRuntime{configuration: configuration, store: store, endpoint: endpoint, log: log,
		cancel: cancel, done: make(chan struct{}), assignments: make(map[seam.OpaqueID]*agentPresenceAssignment),
		reported: make(map[seam.OpaqueID]string)}
	go r.loop(ctx)
	return r
}

func (r *agentPresenceRuntime) Close() {
	if r == nil {
		return
	}
	r.once.Do(r.cancel)
	<-r.done
}

func (r *agentPresenceRuntime) loop(ctx context.Context) {
	defer close(r.done)
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	r.reconcile(ctx)
	for {
		select {
		case <-ctx.Done():
			closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			for id, a := range r.assignments {
				r.withdraw(closeCtx, id, a)
			}
			return
		case <-ticker.C:
			r.reconcile(ctx)
		}
	}
}

func (r *agentPresenceRuntime) desired(ctx context.Context) (map[seam.OpaqueID]seam.StandingRoute, error) {
	observed, err := readConfiguredAgentRoutes(ctx, r.configuration, r.store, false)
	if err != nil {
		if errors.Is(err, errConfiguredAgentRoutesStale) {
			return nil, errPresenceConfigChanged
		}
		return nil, err
	}
	if observed.omittedRoutes > 0 {
		r.log.Warn("agent.presence.assignment_limit", "effect", "routes_beyond_the_limit_are_not_assigned", "module", "shell",
			"cause", "assignment_limit_reached", "requested", len(observed.routes)+len(observed.unavailable)+observed.omittedRoutes, "limit", 128)
	}
	r.reportAgentRefusals(observed)
	desired := make(map[seam.OpaqueID]seam.StandingRoute, len(observed.definitions))
	for _, definition := range observed.definitions {
		if !definition.Enabled || !definition.Standing {
			continue
		}
		if route, found := observed.routes[definition.StandingAgentID]; found {
			desired[definition.StandingAgentID] = route
		}
	}
	return desired, nil
}

func (r *agentPresenceRuntime) reportAgentRefusals(observed configuredAgentRoutes) {
	next := make(map[seam.OpaqueID]string, len(observed.refusals)+len(observed.unavailable))
	for _, definition := range observed.definitions {
		if definition.Enabled && !definition.Standing {
			next[definition.StandingAgentID] = "agent_not_standing"
		}
	}
	for id, cause := range observed.refusals {
		next[id] = cause
	}
	for id, cause := range observed.unavailable {
		next[id] = cause
	}
	for id, cause := range next {
		key := fmt.Sprintf("%d:%s", observed.configRevision, cause)
		if r.reported[id] != key {
			if cause == "agent_not_standing" {
				r.log.Info("agent.presence.assignment_skipped", "module", "agents", "receipt", true, "standing_agent_id", id,
					"config_revision", observed.configRevision, "catalog_revision", observed.catalogRevision, "cause", cause)
			} else if cause == "agent_route_missing" {
				r.log.Info("agent.presence.assignment_pending", "module", "agents", "standing_agent_id", id,
					"config_revision", observed.configRevision, "catalog_revision", observed.catalogRevision, "cause", cause)
			} else if _, unreadable := observed.refusals[id]; unreadable {
				r.log.Warn(unreadableAgentAdvice(id), "effect", "agent_is_not_started_or_routed_until_its_definition_is_removed_or_fixed", "module", "agents",
					"standing_agent_id", id, "config_revision", observed.configRevision, "catalog_revision", observed.catalogRevision, "cause", cause)
			} else {
				r.log.Warn("agent.presence.assignment_refused", "effect", "standing_agent_not_assigned_a_route", "module", "agents", "standing_agent_id", id,
					"config_revision", observed.configRevision, "catalog_revision", observed.catalogRevision, "cause", cause)
			}
		}
		next[id] = key
	}
	for id, was := range r.reported {
		if _, still := next[id]; !still {
			r.log.Info("agent.presence.cause_cleared", "module", "agents", "receipt", true, "standing_agent_id", id,
				"config_revision", observed.configRevision, "catalog_revision", observed.catalogRevision, "previous", was)
		}
	}
	r.reported = next
}

// unreadableAgentAdvice is the warning for an agent whose definition can't be
// read, saying what the operator does about it. Admin offers no Delete for Prime.
func unreadableAgentAdvice(id seam.OpaqueID) string {
	if id == seam.StandingAgentID {
		return "agent definition unreadable; fix its agents entry in Admin > Memory Bank"
	}
	return "agent definition unreadable; delete it in Admin > Agents or fix its agents entry in Admin > Memory Bank"
}

func samePresenceRoute(a, b seam.StandingRoute) bool {
	return a.RouteID == b.RouteID && a.Revision == b.Revision && a.Target.StandingAgentID == b.Target.StandingAgentID && a.Target.ConversationID == b.Target.ConversationID
}

func (r *agentPresenceRuntime) reconcile(lifetime context.Context) {
	defer r.publish()
	ctx, cancel := context.WithTimeout(lifetime, 5*time.Second)
	defer cancel()
	desired, err := r.desired(ctx)
	if err != nil {
		r.failure("assignment_read", "", err)
		return
	}
	for id, a := range r.assignments {
		route, found := desired[id]
		if !found || !samePresenceRoute(a.route, route) {
			if r.withdraw(ctx, id, a) {
				delete(r.assignments, id)
			}
		}
	}
	for id, route := range desired {
		a := r.assignments[id]
		if a == nil {
			a = &agentPresenceAssignment{route: route}
			r.assignments[id] = a
		}
		if !samePresenceRoute(a.route, route) {
			continue
		}
		// A registration may expire while the process is stalled.
		// Register a new identity; never renew a dead lease into existence.
		if a.command == "" && a.registration != nil && !a.registration.ExpiresAt.After(time.Now()) {
			a.registration, a.command, a.action = nil, "", ""
			a.route = route
		}
		if a.registration == nil {
			r.mutate(ctx, id, a, "register")
		} else {
			r.mutate(ctx, id, a, "renew")
		}
	}
}

func (r *agentPresenceRuntime) publish() {
	views := make(map[seam.OpaqueID]seam.AgentPresenceView, len(r.assignments))
	for id, a := range r.assignments {
		if a.registration != nil {
			views[id] = *a.registration
		}
	}
	r.mu.Lock()
	r.published = views
	r.mu.Unlock()
}
