package main

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// observe reports an agent's status from this host's message runtime, the one
// place its accepted work lives. A presence registration rides along as detail
// and never decides status: a non-standing agent such as Prime has none and
// still runs every turn it is given.
func (r *agentPresenceRuntime) observe(ctx context.Context, messages *message.Authority, id seam.OpaqueID) (*seam.AgentRuntimeObservation, string, string) {
	out := &seam.AgentRuntimeObservation{Scope: "this_host", ObservedAt: time.Now().UTC()}
	r.mu.RLock()
	known, found := r.published[id]
	r.mu.RUnlock()
	if found {
		registration, err := r.store.ReadAgentPresenceRegistration(ctx, known.RegistrationID)
		if err != nil {
			r.failure("presence_read", id, err)
		} else {
			out.Registration = &registration
		}
	}
	activity, err := messages.ReadAgentWork(ctx, id)
	if err != nil {
		r.failure("activity_read", id, err)
		return out, "unavailable", "Accepted work could not be read: " + err.Error()
	}
	out.Activity = &activity
	out.ObservedAt = activity.ObservedAt
	if !activity.Available || activity.Closing {
		return out, "unavailable", "This host's message runtime is closing."
	}
	if len(activity.Operations) == 0 {
		return out, "available", "No accepted work is running for this agent."
	}
	for _, op := range activity.Operations {
		if op.State != seam.ActiveWorkOperatorWait {
			return out, "working", "This agent has accepted work running; operation details identify its conversation."
		}
	}
	return out, "held", "This agent's accepted work is waiting for operator action."
}
