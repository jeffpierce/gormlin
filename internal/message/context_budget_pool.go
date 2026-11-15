package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadContextPoolBudgets captures current settings once and overlays frozen
// settings only for exact active members. No authority lock crosses a callback.
func (a *Authority) ReadContextPoolBudgets(ctx context.Context, id seam.OpaqueID, routes []seam.RouteModelIntent) (seam.ContextPoolBudgetRead, error) {
	if id == "" || len(routes) == 0 || len(routes) > routing.MaxMembers {
		return seam.ContextPoolBudgetRead{}, errContextBudgetTarget
	}
	for _, route := range routes {
		if !route.Complete() || route.IsPool() {
			return seam.ContextPoolBudgetRead{}, errContextBudgetTarget
		}
	}
	before, err := a.poolActiveBudgets(id, routes)
	if err != nil {
		return seam.ContextPoolBudgetRead{}, err
	}
	coordinates, ok := a.store.(seam.ConversationCoordinateReader)
	if !ok {
		return seam.ContextPoolBudgetRead{}, errContextBudgetTarget
	}
	coordinate, err := coordinates.ReadConversationCoordinate(ctx, id)
	if err != nil || coordinate.ConversationID != id || coordinate.StandingAgentID == "" {
		return seam.ContextPoolBudgetRead{}, errContextBudgetTarget
	}
	revision, general, err := a.readContextBudgetConfig(ctx)
	if err != nil || revision.String() == "" || a.standingAgents == nil {
		return seam.ContextPoolBudgetRead{}, errContextBudgetSettings
	}
	definition, err := a.standingAgents.ResolveStandingAgent(ctx, revision, coordinate.StandingAgentID)
	if err != nil || (definition != nil && (definition.StandingAgentID != coordinate.StandingAgentID || definition.Revision == 0 || !definition.Enabled)) {
		return seam.ContextPoolBudgetRead{}, errContextBudgetSettings
	}
	settings, err := seam.CaptureAcceptedModelRequestSettings(general, definition)
	if err != nil || settings == nil || settings.MaxTokens < 1 {
		return seam.ContextPoolBudgetRead{}, errContextBudgetSettings
	}
	choice, choiceRevision, err := a.poolWindowChoice(ctx, id)
	if err != nil {
		return seam.ContextPoolBudgetRead{}, errContextBudgetSettings
	}
	out := make([]seam.ContextBudgetSnapshot, len(routes))
	for i, route := range routes {
		s := seam.CloneModelRequestSettings(settings)
		seam.ApplyWindowPolicy(s, general, route.AccountID, choice)
		out[i] = seam.ContextBudgetSnapshot{Source: seam.ContextBudgetCurrent, ConfigRevision: revision,
			StandingAgentID: coordinate.StandingAgentID, RequestSettings: s, Compaction: general.ContextCompaction}
		if before.snapshots[i] != nil {
			out[i] = *before.snapshots[i]
		}
	}
	confirmedCoordinate, err := coordinates.ReadConversationCoordinate(ctx, id)
	if err != nil || confirmedCoordinate != coordinate {
		return seam.ContextPoolBudgetRead{}, errContextBudgetSettings
	}
	confirmedChoice, confirmedChoiceRevision, err := a.poolWindowChoice(ctx, id)
	if err != nil || choice != confirmedChoice || choiceRevision != confirmedChoiceRevision {
		return seam.ContextPoolBudgetRead{}, errContextBudgetSettings
	}
	confirmedRevision, _, err := a.readContextBudgetConfig(ctx)
	if err != nil || confirmedRevision.String() != revision.String() {
		return seam.ContextPoolBudgetRead{}, errContextBudgetSettings
	}
	after, err := a.poolActiveBudgets(id, routes)
	if err != nil {
		return seam.ContextPoolBudgetRead{}, err
	}
	if before.revision != after.revision || !samePoolOwners(before.owners, after.owners) {
		return seam.ContextPoolBudgetRead{}, errContextBudgetSettings
	}
	if err := ctx.Err(); err != nil {
		return seam.ContextPoolBudgetRead{}, err
	}
	return seam.ContextPoolBudgetRead{Snapshots: out, OwnerRevision: after.revision, ChoiceRevision: choiceRevision, Coordinate: coordinate}, nil
}

func (a *Authority) poolWindowChoice(ctx context.Context, id seam.OpaqueID) (string, int64, error) {
	if reader, ok := a.store.(seam.ConversationWindowChoiceRevisionReader); ok {
		return reader.ReadConversationWindowChoiceRevision(ctx, id)
	}
	if _, ok := a.store.(seam.ConversationWindowChoiceStore); ok {
		return "", 0, errContextBudgetSettings
	}
	return "", 0, nil
}

type poolActiveSnapshot struct {
	owners    map[seam.OpaqueID]*opState
	revision  uint64
	snapshots []*seam.ContextBudgetSnapshot
}

func (a *Authority) poolActiveBudgets(id seam.OpaqueID, routes []seam.RouteModelIntent) (poolActiveSnapshot, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := poolActiveSnapshot{revision: a.poolOwnerRevision, owners: make(map[seam.OpaqueID]*opState), snapshots: make([]*seam.ContextBudgetSnapshot, len(routes))}
	for _, op := range a.inFlight {
		if op == nil || op.terminal || op.conversationID != id {
			continue
		}
		if op.operationID == "" {
			return out, errContextBudgetAmbiguous
		}
		out.owners[op.operationID] = op
		if len(out.owners) > 1 {
			return out, errContextBudgetAmbiguous
		}
		for i := range routes {
			target := seam.ContextWindowTarget{ConversationID: id, RouteModel: &routes[i]}
			if !contextBudgetSelectionMatches(op, target) {
				continue
			}
			if out.snapshots[i] != nil {
				return out, errContextBudgetAmbiguous
			}
			if op.requestSettings == nil || op.requestSettings.MaxTokens < 1 || op.configRevision.String() == "" || op.standingAgentID == "" {
				return out, errContextBudgetSettings
			}
			s := seam.ContextBudgetSnapshot{Source: seam.ContextBudgetAccepted, ConfigRevision: op.configRevision,
				StandingAgentID: op.standingAgentID, OperationID: op.operationID,
				RequestSettings: seam.CloneModelRequestSettings(op.requestSettings), Compaction: op.generalSettings.ContextCompaction}
			out.snapshots[i] = &s
		}
	}
	return out, nil
}

func samePoolOwners(a, b map[seam.OpaqueID]*opState) bool {
	if len(a) != len(b) {
		return false
	}
	for id, op := range a {
		if b[id] != op {
			return false
		}
	}
	return true
}
