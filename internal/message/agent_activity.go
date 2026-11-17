package message

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var errAgentActivityAuthorityNil = errors.New("message authority is unavailable")
var errAgentActivityIdentityMissing = errors.New("standing agent and conversation identities are required")
var errAgentActivityAgentMissing = errors.New("standing agent identity is required")

// ReadActiveWork is a host-local, read-only projection. It intentionally
// reads only journal-admitted entries from inFlight; provisional validation,
// rejected commands, and terminal receipts are not active work.
func (a *Authority) ReadActiveWork(ctx context.Context, standingAgentID, conversationID seam.OpaqueID) (seam.AgentActivitySnapshot, error) {
	if standingAgentID == "" || conversationID == "" {
		return seam.AgentActivitySnapshot{}, errAgentActivityIdentityMissing
	}
	return a.readActiveWork(ctx, standingAgentID, conversationID, false)
}

// ReadAgentWork is the explicit all-conversations projection used by host
// runtime membership. Empty conversation_id is meaningful only here; every
// returned operation still carries its exact conversation identity.
func (a *Authority) ReadAgentWork(ctx context.Context, standingAgentID seam.OpaqueID) (seam.AgentActivitySnapshot, error) {
	if standingAgentID == "" {
		return seam.AgentActivitySnapshot{}, errAgentActivityAgentMissing
	}
	return a.readActiveWork(ctx, standingAgentID, "", true)
}

// ReadAllAgentWork is the host-wide projection the work count reads: every
// journal-admitted operation of every standing agent, in one walk of the
// in-flight registry under a.mu. Nothing is left out of it.
func (a *Authority) ReadAllAgentWork(ctx context.Context) (seam.AgentActivitySnapshot, error) {
	return a.readActiveWork(ctx, "", "", true)
}

func (a *Authority) readActiveWork(ctx context.Context, standingAgentID, conversationID seam.OpaqueID, allConversations bool) (seam.AgentActivitySnapshot, error) {
	if a == nil {
		return seam.AgentActivitySnapshot{}, errAgentActivityAuthorityNil
	}
	if err := ctx.Err(); err != nil {
		return seam.AgentActivitySnapshot{}, err
	}
	now := time.Now().UTC()
	a.mu.Lock()
	items := make([]seam.ActiveWorkItem, 0)
	for _, op := range a.inFlight {
		if !op.journalAdmitted || op.terminal || (standingAgentID != "" && op.standingAgentID != standingAgentID) || (!allConversations && op.conversationID != conversationID) {
			continue
		}
		state := seam.ActiveWorkQueued
		switch {
		case op.cancelRequested:
			state = seam.ActiveWorkCancelling
		case op.operatorWaitActive:
			state = seam.ActiveWorkOperatorWait
		case op.policyParkID != "" && op.parked && !op.executionActive:
			state = seam.ActiveWorkOperatorWait
		case op.dispatchStarted:
			state = seam.ActiveWorkRunning
		}
		item := seam.ActiveWorkItem{
			OperationID: op.operationID, AttemptID: op.attemptID,
			ConfigRevision: op.configRevision, StandingAgentID: op.standingAgentID,
			ConversationID: op.conversationID, State: state, AcceptedAt: op.acceptedAt,
		}
		if state == seam.ActiveWorkRunning {
			// Lock order a.mu -> pacer.mu; the pacer never calls back under its lock.
			item.ProviderWait = a.requestPacer.activeWait(op.operationID)
		}
		items = append(items, item)
	}
	closing := a.closing
	available := a.journal != nil && !closing
	a.mu.Unlock()
	sort.Slice(items, func(i, j int) bool {
		if items[i].AcceptedAt.Equal(items[j].AcceptedAt) {
			return items[i].OperationID < items[j].OperationID
		}
		return items[i].AcceptedAt.Before(items[j].AcceptedAt)
	})
	// The host-wide read (no agent named) keeps every operation.
	truncated := standingAgentID != "" && len(items) > seam.MaxActiveWorkItems
	if truncated {
		items = items[:seam.MaxActiveWorkItems]
	}
	return seam.AgentActivitySnapshot{
		StandingAgentID: standingAgentID, ConversationID: conversationID,
		Scope: func() string {
			if standingAgentID == "" {
				return "all_agents"
			}
			if allConversations {
				return "all_conversations"
			}
			return "conversation"
		}(),
		AllConversations: allConversations,
		Operations:       items, ObservedAt: now, Available: available,
		Closing: closing, Truncated: truncated,
	}, nil
}
