package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var (
	errContextBudgetTarget    = errors.New("context_budget_target_unavailable")
	errContextBudgetAmbiguous = errors.New("context_budget_active_owner_ambiguous")
	errContextBudgetSettings  = errors.New("context_budget_settings_unavailable")
)

// ReadContextBudget returns the exact accepted settings while work is active.
// When idle it reads conversation identity and one current configuration view,
// then rechecks active work so a concurrent Send takes precedence.
func (a *Authority) ReadContextBudget(ctx context.Context, target seam.ContextWindowTarget) (seam.ContextBudgetSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return seam.ContextBudgetSnapshot{}, err
	}
	if target.ConversationID == "" || (target.Binding == nil) == (target.RouteModel == nil) {
		return seam.ContextBudgetSnapshot{}, errContextBudgetTarget
	}
	if snapshot, found, err := a.acceptedContextBudget(target); found || err != nil {
		return snapshot, err
	}
	var account seam.OpaqueID
	if target.RouteModel != nil {
		account = target.RouteModel.AccountID
	} else {
		account = target.Binding.AccountID
	}
	snapshot, idleErr := a.readCurrentContextBudget(ctx, target.ConversationID, account)
	// An operation may be admitted while identity/configuration reads are in
	// progress. Its frozen settings take precedence even when the idle read fails.
	if accepted, found, err := a.acceptedContextBudget(target); found || err != nil {
		return accepted, err
	}
	return snapshot, idleErr
}

// readCurrentContextBudget resolves the settings a Send would capture now,
// including the selected account's full-input-window opt-in.
func (a *Authority) readCurrentContextBudget(ctx context.Context, conversationID, accountID seam.OpaqueID) (seam.ContextBudgetSnapshot, error) {
	coordinates, ok := a.store.(seam.ConversationCoordinateReader)
	if !ok {
		return seam.ContextBudgetSnapshot{}, errContextBudgetTarget
	}
	conversation, err := coordinates.ReadConversationCoordinate(ctx, conversationID)
	if err != nil {
		if ctx.Err() != nil {
			return seam.ContextBudgetSnapshot{}, ctx.Err()
		}
		return seam.ContextBudgetSnapshot{}, errContextBudgetTarget
	}
	if conversation.ConversationID != conversationID || conversation.StandingAgentID == "" {
		return seam.ContextBudgetSnapshot{}, errContextBudgetTarget
	}
	revision, general, err := a.readContextBudgetConfig(ctx)
	if err != nil || revision.String() == "" {
		if ctx.Err() != nil {
			return seam.ContextBudgetSnapshot{}, ctx.Err()
		}
		return seam.ContextBudgetSnapshot{}, errContextBudgetSettings
	}
	var definition *seam.StandingAgentDefinition
	if conversation.StandingAgentID != "" && a.standingAgents != nil {
		definition, err = a.standingAgents.ResolveStandingAgent(ctx, revision, conversation.StandingAgentID)
		if err != nil {
			if ctx.Err() != nil {
				return seam.ContextBudgetSnapshot{}, ctx.Err()
			}
			return seam.ContextBudgetSnapshot{}, errContextBudgetSettings
		}
		if definition != nil && (definition.StandingAgentID != conversation.StandingAgentID || definition.Revision == 0 || !definition.Enabled) {
			return seam.ContextBudgetSnapshot{}, errContextBudgetSettings
		}
	} else if conversation.StandingAgentID != "" {
		return seam.ContextBudgetSnapshot{}, errContextBudgetSettings
	}
	settings, err := seam.CaptureAcceptedModelRequestSettings(general, definition)
	if err != nil || settings == nil || settings.MaxTokens < 1 {
		if ctx.Err() != nil {
			return seam.ContextBudgetSnapshot{}, ctx.Err()
		}
		return seam.ContextBudgetSnapshot{}, errContextBudgetSettings
	}
	windowChoice, err := a.readWindowChoice(ctx, seam.SurfaceEndpoint{}, conversationID)
	if err != nil {
		if ctx.Err() != nil {
			return seam.ContextBudgetSnapshot{}, ctx.Err()
		}
		return seam.ContextBudgetSnapshot{}, errContextBudgetSettings
	}
	seam.ApplyWindowPolicy(settings, general, accountID, windowChoice)
	if err := ctx.Err(); err != nil {
		return seam.ContextBudgetSnapshot{}, err
	}
	return seam.ContextBudgetSnapshot{Source: seam.ContextBudgetCurrent, ConfigRevision: revision,
		StandingAgentID: conversation.StandingAgentID, RequestSettings: settings, Compaction: general.ContextCompaction}, nil
}

func (a *Authority) readContextBudgetConfig(ctx context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
	if a.readAdmissionConfig != nil {
		return a.readAdmissionConfig(ctx)
	}
	if a.readConfigRevision == nil || a.readGeneralSettings == nil {
		return seam.ConfigRevision{}, seam.GeneralSettings{}, errContextBudgetSettings
	}
	revision, err := a.readConfigRevision(ctx)
	if err != nil {
		return seam.ConfigRevision{}, seam.GeneralSettings{}, err
	}
	settings, err := a.readGeneralSettings(ctx)
	if err != nil {
		return seam.ConfigRevision{}, seam.GeneralSettings{}, err
	}
	confirmed, err := a.readConfigRevision(ctx)
	if err != nil {
		return seam.ConfigRevision{}, seam.GeneralSettings{}, err
	}
	if revision.String() != confirmed.String() {
		return seam.ConfigRevision{}, seam.GeneralSettings{}, errContextBudgetSettings
	}
	return revision, settings, nil
}

// ContextBudgetFailureReason maps reader failures to a fixed, body-free code.
func ContextBudgetFailureReason(err error) string {
	switch {
	case errors.Is(err, errContextBudgetAmbiguous):
		return "active_owner_ambiguous"
	case errors.Is(err, errContextBudgetSettings):
		return "budget_settings_unavailable"
	case errors.Is(err, errContextBudgetTarget):
		return "conversation_or_target_unavailable"
	case errors.Is(err, context.Canceled):
		return "budget_read_cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "budget_read_timeout"
	default:
		return "budget_read_failed"
	}
}

func (a *Authority) acceptedContextBudget(target seam.ContextWindowTarget) (seam.ContextBudgetSnapshot, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var match *opState
	for _, op := range a.inFlight {
		if op == nil || op.terminal || op.conversationID != target.ConversationID || !contextBudgetSelectionMatches(op, target) {
			continue
		}
		if match != nil {
			return seam.ContextBudgetSnapshot{}, true, errContextBudgetAmbiguous
		}
		match = op
	}
	if match == nil {
		return seam.ContextBudgetSnapshot{}, false, nil
	}
	if match.requestSettings == nil || match.requestSettings.MaxTokens < 1 || match.configRevision.String() == "" ||
		match.standingAgentID == "" || match.operationID == "" {
		return seam.ContextBudgetSnapshot{}, true, errContextBudgetSettings
	}
	return seam.ContextBudgetSnapshot{Source: seam.ContextBudgetAccepted, ConfigRevision: match.configRevision,
		StandingAgentID: match.standingAgentID, OperationID: match.operationID,
		RequestSettings: seam.CloneModelRequestSettings(match.requestSettings),
		Compaction:      match.generalSettings.ContextCompaction}, true, nil
}

func acceptedContextBudget(job *dispatchJob) seam.ContextBudgetSnapshot {
	if job == nil || job.op == nil || job.op.requestSettings == nil {
		return seam.ContextBudgetSnapshot{Source: seam.ContextBudgetUnavailable}
	}
	return seam.ContextBudgetSnapshot{Source: seam.ContextBudgetAccepted, ConfigRevision: job.op.configRevision,
		StandingAgentID: job.op.standingAgentID, OperationID: job.op.operationID,
		RequestSettings: seam.CloneModelRequestSettings(job.op.requestSettings),
		Compaction:      job.op.generalSettings.ContextCompaction}
}

// requestContextBudget uses the detached request that dispatch will actually
// consume. In production it is a clone of op.requestSettings; the compatibility
// fallback covers legacy callers that captured only DispatchRequest settings.
func requestContextBudget(job *dispatchJob, req seam.DispatchRequest) seam.ContextBudgetSnapshot {
	snapshot := acceptedContextBudget(job)
	if req.RequestSettings == nil {
		return snapshot
	}
	snapshot.Source = seam.ContextBudgetAccepted
	snapshot.RequestSettings = seam.CloneModelRequestSettings(req.RequestSettings)
	if snapshot.RequestSettings.MaxTokens < 1 && req.MaxTokens > 0 {
		snapshot.RequestSettings.MaxTokens = req.MaxTokens
	}
	return snapshot
}

func contextBudgetSelectionMatches(op *opState, target seam.ContextWindowTarget) bool {
	if target.RouteModel != nil {
		return op.routeModel != nil && seam.SameRouteModelSelection(op.routeModel.RouteModelIntent, *target.RouteModel)
	}
	if target.Binding == nil || op.routeModel != nil {
		return false
	}
	accepted, selected := op.binding.Intent(), target.Binding.Intent()
	return accepted == selected
}
