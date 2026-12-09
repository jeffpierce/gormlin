package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

func (r *Router) routeForMessage(schema string) routeHandler {
	switch schema {
	case SchemaImageImport:
		return r.routeImageImport
	case SchemaMessageSend:
		return r.routeSend
	case SchemaMessageCancel:
		return r.routeCancel
	case SchemaTranscriptLoad, SchemaTranscriptLoadPage:
		return r.routeTranscriptLoad
	case SchemaChildResultNavigation, SchemaChildResultObservation, SchemaChildResultCaptureRefusals, SchemaChildResultLabel:
		return r.routeChildResult
	case SchemaChildResultLabels:
		return r.routeChildResultLabels
	case SchemaRecoveryInspect:
		return r.routeRecoveryInspect
	case SchemaRecoveryContinue:
		return r.routeRecoveryContinue
	case SchemaRecoveryPreview:
		return r.routeRecoveryPreview
	case SchemaRecoveryAdopt:
		return r.routeRecoveryAdopt
	case SchemaRecoveryStop:
		return r.routeRecoveryStop
	case SchemaConversationWorkspace:
		return r.routeConversationWorkspace
	case SchemaRoutePools:
		return r.routeRoutePools
	case SchemaSecureBrowsing:
		return r.routeSecureBrowsing
	case SchemaConversationModelChoice:
		return r.routeConversationModelChoice
	case SchemaConversationSelection, SchemaAgentRoute, SchemaConversationWindowState:
		return r.routeAgentContinuity
	case SchemaAgentRetire, SchemaAgentRestore, SchemaAgentRetired:
		return r.routeAgentLifecycle
	case SchemaGoalsRead, SchemaGoalsApply:
		return r.routeGoals
	case SchemaGoalEfficiencyRubric, SchemaGoalEfficiencyAcceptance, SchemaGoalEfficiencyAssess, SchemaGoalEfficiencyHistory:
		return r.routeGoalEfficiency
	case seam.SchemaDiscordAdminRead, seam.SchemaDiscordAdminApply:
		return r.routeDiscordAdmin
	case seam.SchemaDiscordDeliveryHistory, seam.SchemaDiscordDeliveryReroute:
		return r.routeDiscordDelivery
	}
	return nil
}
