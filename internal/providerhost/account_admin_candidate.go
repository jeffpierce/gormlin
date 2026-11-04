package providerhost

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// candidateInvalid refuses an account change whose next provider graph is not
// valid, and says which rule failed in the message itself. Provider graph
// validation text names configuration identities and labels only.
func (a *AccountAdmin) candidateInvalid(request seam.ProviderAccountUpdate, state config.ProviderState, err error) error {
	rule := candidateRule(state, err)
	a.log.Info("provider account update candidate invalid", "module", "config", "receipt", true, "command_id", request.CommandID,
		"account_id", request.AccountID, "action", request.Action, "cause", boundedCause(err), "rule", rule)
	return accountErrorMessage(seam.CodeConfigInvalid, "account_candidate_invalid",
		"Gormlin could not build valid provider settings with this change: "+rule+". Nothing was changed.")
}

// candidateRule is the first structural rule the candidate breaks, in a plain
// sentence, else the bounded inner cause the planner reported.
func candidateRule(state config.ProviderState, err error) string {
	report := state.Desired.ValidateStructure(providerconfig.DefaultRegistry())
	if !report.Valid() {
		return validationSentence(report.Errors[0])
	}
	var failure *startupFailure
	if errors.As(err, &failure) && failure != nil && failure.err != nil {
		return boundedDetail(failure.err)
	}
	return boundedCause(err)
}

func validationSentence(item providerconfig.ValidationError) string {
	where := boundedText(item.Path)
	detail := boundedText(item.Message)
	switch item.Code {
	case providerconfig.ErrorInvalidReference:
		return "a setting at " + where + " still points at something this change removes (" + detail + ")"
	case providerconfig.ErrorDefaultUnavailable:
		return "the conversation default model at " + where + " would point at a model this change switches off"
	case providerconfig.ErrorFallbackCycle, providerconfig.ErrorDuplicateStep:
		return "a fallback policy at " + where + " would become invalid (" + detail + ")"
	case providerconfig.ErrorMissingGrant, providerconfig.ErrorDuplicateGrant:
		return "a credential's route permissions at " + where + " would no longer match its routes (" + detail + ")"
	case providerconfig.ErrorAccountCrossing:
		return "a route or model at " + where + " would use another account's credential or payer (" + detail + ")"
	}
	return where + ": " + detail
}

func boundedText(value string) string {
	return boundedDetail(errors.New(value))
}
