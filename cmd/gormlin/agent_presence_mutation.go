package main

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var errPresenceConfigChanged = errors.New("agent presence configuration changed during assignment read")

func (r *agentPresenceRuntime) mutate(ctx context.Context, id seam.OpaqueID, a *agentPresenceAssignment, wanted string) bool {
	// Preserve the complete original request until its result is known. A lost
	// acknowledgement must not create another registration or lease revision.
	if a.command == "" {
		a.command, a.action = seam.NewOpaqueID(), wanted
	}
	var result seam.AgentPresenceMutation
	var err error
	switch a.action {
	case "register":
		target := a.route.Target
		result, err = r.store.RegisterAgentPresence(ctx, seam.AgentPresenceRegisterCommand{
			CommandID: a.command, Endpoint: r.endpoint, StandingAgentID: id,
			RouteID: a.route.RouteID, RouteRevision: a.route.Revision,
			ConversationID: target.ConversationID, HeadID: target.HeadID, Generation: target.Generation, LeaseSeconds: 30})
	case "renew":
		result, err = r.store.RenewAgentPresence(ctx, seam.AgentPresenceRenewCommand{
			CommandID: a.command, Endpoint: r.endpoint, RegistrationID: a.registration.RegistrationID,
			ExpectedLeaseRevision: a.registration.LeaseRevision, LeaseSeconds: 30})
	case "withdraw":
		result, err = r.store.WithdrawAgentPresence(ctx, seam.AgentPresenceWithdrawCommand{
			CommandID: a.command, Endpoint: r.endpoint, RegistrationID: a.registration.RegistrationID,
			ExpectedLeaseRevision: a.registration.LeaseRevision})
	}
	if err != nil {
		r.failure(a.action, id, err)
		var typed seam.TypedError
		if errors.As(err, &typed) {
			// These validation outcomes occur after exact replay lookup and before
			// any mutation. Only this proven refusal permits a fresh request.
			if a.action == "register" && (typed.Code == seam.CodeStandingRouteStale || typed.Code == seam.CodeGenerationStale || typed.Code == seam.CodeAgentUnavailable) {
				delete(r.assignments, id)
			} else if typed.Code == seam.CodePresenceLeaseStale {
				delete(r.assignments, id)
			}
		}
		return false
	}
	r.log.Debug("agent.presence.mutation", "module", "shell", "action", a.action,
		"command_id", result.CommandID, "receipt_id", result.ReceiptID,
		"agent_id", id, "registration_id", result.Registration.RegistrationID,
		"endpoint_id", r.endpoint.EndpointID, "endpoint_generation", r.endpoint.Generation,
		"conversation_id", result.Registration.ConversationID,
		"route_id", result.Registration.RouteID, "route_revision", result.Registration.RouteRevision,
		"lease_revision", result.Registration.LeaseRevision, "expires_at", result.Registration.ExpiresAt)
	a.registration = &result.Registration
	a.command, a.action = "", ""
	return true
}

func (r *agentPresenceRuntime) withdraw(ctx context.Context, id seam.OpaqueID, a *agentPresenceAssignment) bool {
	if a.command != "" && a.action != "withdraw" && !r.mutate(ctx, id, a, a.action) {
		return false
	}
	if a.registration == nil || a.registration.State == seam.PresenceWithdrawn {
		return true
	}
	return r.mutate(ctx, id, a, "withdraw")
}

func (r *agentPresenceRuntime) failure(action string, id seam.OpaqueID, err error) {
	r.log.Warn("agent.presence.failed", "module", "shell", "action", action,
		"agent_id", id, "endpoint_id", r.endpoint.EndpointID,
		"endpoint_generation", r.endpoint.Generation, "cause", err.Error())
}
