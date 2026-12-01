package main

import (
	"context"
	"errors"
	"time"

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
		result, err = r.store.RegisterAgentPresence(ctx, seam.AgentPresenceRegisterCommand{
			CommandID: a.command, Endpoint: r.endpoint, StandingAgentID: id, LeaseSeconds: 30})
	case "renew":
		result, err = r.store.RenewAgentPresence(ctx, seam.AgentPresenceRenewCommand{
			CommandID: a.command, Endpoint: r.endpoint, RegistrationID: a.registration.RegistrationID, LeaseSeconds: 30})
	case "withdraw":
		result, err = r.store.WithdrawAgentPresence(ctx, seam.AgentPresenceWithdrawCommand{
			CommandID: a.command, Endpoint: r.endpoint, RegistrationID: a.registration.RegistrationID})
	}
	if err != nil {
		r.failure(a.action, id, err)
		var typed seam.TypedError
		if errors.As(err, &typed) {
			// These validation outcomes occur after exact replay lookup and before
			// any mutation, so a fresh request is safe: the agent has no route
			// to be present on, or the registration no longer exists.
			if (a.action == "register" && typed.Code == seam.CodeAgentUnavailable) || typed.Code == seam.CodePresenceRegistration {
				delete(r.assignments, id)
			}
		}
		return false
	}
	if a.action == "register" {
		if failure, found := r.failures[id]; found {
			if failure.warned {
				r.log.Info("agent.presence.recovered", "module", "agents", "receipt", true,
					"standing_agent_id", id, "previous_cause", failure.warningCause,
					"failed_reconciles", failure.count, "effect", "agent_registered")
			}
			delete(r.failures, id)
		}
	}
	r.log.Debug("agent.presence.mutation", "module", "shell", "action", a.action,
		"command_id", result.CommandID, "receipt_id", result.ReceiptID,
		"agent_id", id, "registration_id", result.Registration.RegistrationID,
		"endpoint_id", r.endpoint.EndpointID,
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
	if action == "register" && id != "" {
		now := time.Now()
		failure := r.failures[id]
		cause := err.Error()
		if failure.count == 0 || (!failure.warned && failure.cause != cause) {
			failure.count = 0
			failure.since = now
		}
		failure.count++
		failure.cause = cause
		if !failure.warned && (failure.count >= 3 || now.Sub(failure.since) >= 30*time.Second) {
			failure.warned = true
			failure.warningCause = failure.cause
			r.log.Warn("agent.presence.failed", "effect", "agent cannot be reached", "module", "agents",
				"action", action, "agent_id", id, "endpoint_id", r.endpoint.EndpointID,
				"cause", err.Error(), "failed_reconciles", failure.count,
				"unregistered_for_ms", now.Sub(failure.since).Milliseconds(),
				"operator_action", "Check the agent route and retry registration.")
		} else if !failure.warned {
			r.log.Debug("agent.presence.retry_scheduled", "module", "agents", "receipt", true,
				"action", action, "agent_id", id, "endpoint_id", r.endpoint.EndpointID,
				"cause", err.Error(), "failed_reconciles", failure.count,
				"retry_at", now.Add(presenceRetryDelay(failure.count)))
		}
		r.failures[id] = failure
		return
	}
	r.log.Warn("agent.presence.failed", "effect", "agent_presence_change_not_applied", "module", "shell", "action", action,
		"agent_id", id, "endpoint_id", r.endpoint.EndpointID,
		"cause", err.Error())
}

func presenceRetryDelay(failedReconciles int) time.Duration {
	delay := time.Second
	for i := 1; i < failedReconciles && delay < 30*time.Second; i++ {
		delay *= 2
	}
	if delay > 30*time.Second {
		return 30 * time.Second
	}
	return delay
}
