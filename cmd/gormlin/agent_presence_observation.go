package main

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *agentPresenceRuntime) observe(ctx context.Context, messages *message.Authority, id seam.OpaqueID) (*seam.AgentRuntimeObservation, string, string) {
	out := &seam.AgentRuntimeObservation{Scope: "this_host", ObservedAt: time.Now().UTC()}
	r.mu.RLock()
	known, found := r.published[id]
	closing := r.closing
	r.mu.RUnlock()
	if closing {
		return out, "unknown", "This host is shutting down."
	}
	if !found {
		return out, "unknown", "No current runtime assignment is observed on this host."
	}
	registration, err := r.store.ReadAgentPresenceRegistration(ctx, r.endpoint, known.RegistrationID)
	if err != nil {
		r.failure("presence_read", id, err)
		return out, "unknown", "This host's runtime registration could not be read."
	}
	out.Registration = &registration
	if registration.State != seam.PresenceRegistered || !registration.ExpiresAt.After(time.Now()) {
		return out, "unknown", "This host's runtime registration is no longer current."
	}
	route, err := r.store.ReadAgentRoute(ctx, id)
	if err != nil || route.RouteID != registration.RouteID || route.Revision != registration.RouteRevision || route.Target.ConversationID != registration.ConversationID {
		return out, "unknown", "The canonical route no longer matches this runtime assignment."
	}
	activity, err := messages.ReadAgentWork(ctx, id)
	if err != nil {
		r.failure("activity_read", id, err)
		return out, "unknown", "Accepted work on this host could not be observed."
	}
	out.Activity = &activity
	out.ObservedAt = activity.ObservedAt
	if !activity.Available || activity.Closing {
		return out, "unknown", "This host's message runtime is unavailable."
	}
	if len(activity.Operations) == 0 {
		if activity.Truncated {
			return out, "unknown", "The activity observation is incomplete."
		}
		return out, "available", "Registered on this host; no active accepted work is observed for this agent."
	}
	for _, op := range activity.Operations {
		if op.State != seam.ActiveWorkOperatorWait {
			return out, "working", "This host has active accepted work for this agent; operation details identify its conversation."
		}
	}
	if activity.Truncated {
		return out, "working", "This host has accepted work; the bounded observation is incomplete."
	}
	return out, "held", "This host's accepted work for this agent is waiting for operator action."
}
