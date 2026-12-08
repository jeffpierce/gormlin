package bridge

import (
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// This allowlist is purpose-specific. Unknown/mutating queries and commands
// remain ordinary even when their implementation uses a diagnostic lane.
// Each actual route still performs its full payload/target validation.
func closeSafeRequest(env Envelope) bool {
	var command struct {
		Action string `json:"action"`
	}
	decoded := json.Unmarshal(env.Payload, &command) == nil
	if env.Kind == KindQuery {
		switch env.SchemaVersion {
		case SchemaHostDiagnostics, SchemaProviderTopologyRead, SchemaMCPStatus, SchemaMS365Status,
			SchemaAskUserPending, SchemaPermissionGrants, seam.SchemaWebMCPState,
			SchemaUsageSummary, seam.SchemaUsageHistory, seam.SchemaBillingReport,
			SchemaConversationFrames, SchemaConversationCatalog, seam.SchemaPricingStatus,
			SchemaLiveControlQuery, SchemaLiveControlRead, SchemaLiveControlHistory,
			SchemaJobsList, SchemaJobsStatus, SchemaJobsOutput, SchemaJobsHeldResults, seam.SchemaJobsActions, SchemaContextStatus,
			seam.WorkerRosterSchema:
			return true
		case seam.SchemaComputerUse:
			return decoded && command.Action == "status"
		case seam.OnboardingWorkspaceSchema, SchemaSecureBrowsing:
			return decoded && command.Action == "read"
		case seam.OnboardingLocalModelsSchema:
			return decoded && (command.Action == "read" || command.Action == "read_setup")
		}
	}
	if env.Kind == KindEvent && (env.SchemaVersion == SchemaStageRect || env.SchemaVersion == SchemaBrowserSecureText) {
		return true
	}
	if env.Kind != KindCommand {
		return false
	}
	switch env.SchemaVersion {
	case SchemaMessageCancel, seam.SchemaRecoveryStop, SchemaAskUserAnswer, SchemaJobsCancel, SchemaPermissionRevoke:
		return true // Replies/cancel target existing retained work only.
	case SchemaBrowserControl:
		return decoded && CloseSafeBrowserAction(seam.BrowserControlAction(command.Action))
	case SchemaWindowControl:
		if !decoded {
			return false
		}
		_, ok := windowControlActions[WindowControlAction(command.Action)]
		return ok
	case seam.SchemaUIEvent:
		return true // Validated host diagnostic/focus observations, not work grants.
	case seam.SchemaComputerUse:
		return decoded && command.Action == "stop"
	case seam.WorkerRosterSchema:
		return decoded && command.Action == "stop"
	case SchemaLiveControlCommand:
		return decoded && command.Action == string(seam.LiveControlStop)
	case seam.OnboardingAPIKeySchema, seam.ProviderRouteEnrollmentSchema, seam.OnboardingWorkspaceSchema, seam.OnboardingLocalModelsSchema:
		return decoded && command.Action == "cancel"
	case SchemaSecureBrowsing:
		return decoded && command.Action == "cancel_sign_in"
	}
	return false
}
