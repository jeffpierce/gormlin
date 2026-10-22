package providerhost

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// duplicateSourceError words a refused duplicate payer with the holder's name
// and, for an environment key, the variable's NAME (never its value).
func duplicateSourceError(cause, holder, routeType, envName string) error {
	message := "Another account already reads this credential."
	variable := "the key in your environment"
	if envName != "" {
		variable += " (" + envName + ")"
	}
	switch cause {
	case "enrollment_environment_key_in_use":
		message = holder + " already uses " + variable + ". To add a second account, choose this provider again and paste the other key."
	case "enrollment_environment_key_matches_pasted":
		message = holder + " already uses this same key (you pasted it into Gormlin), and " + envName + " holds it too, so a second account would bill the same payer twice. Use " + holder + ", or paste the other key instead."
	case "enrollment_sign_in_in_use":
		message = holder + " already uses the Claude sign-in on this computer. A second account reading the same sign-in would bill the same subscription twice, so it was not added. Use " + holder + "."
		if routeType == providerconfig.RouteTypeOpenAISubscriptionAppServer {
			message = holder + " already uses this Codex sign-in."
		}
	case "api_key_already_enrolled":
		message = holder + " already uses this exact key, so it would bill the same payer twice. Paste a different key, or use " + holder + "."
	case "api_key_matches_environment":
		message = holder + " already uses this exact key: it reads it from " + envName + ". A second account on it would bill the same payer twice. Paste a different key, or use " + holder + "."
	}
	return seam.TypedError{Code: seam.CodeConfigConflict, Phase: seam.PhaseValidation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: message, CauseType: seam.RefusalPolicyHold,
		UnderlyingCause: seam.UnderlyingCause{Source: "provider-enrollment", Type: cause, Message: message}}
}

// accountDisplayName is the name Admin's account list shows: its label, else
// its effective shortname, else its identity.
func accountDisplayName(snapshot config.Snapshot, accountID string) string {
	if snapshot.Config.Providers == nil {
		return "Account " + accountID
	}
	desired := snapshot.Config.Providers.Desired
	for _, account := range desired.Accounts {
		if account.ID == accountID && strings.TrimSpace(account.Label) != "" {
			return account.Label
		}
	}
	if name := providerconfig.AccountShortnames(desired)[accountID]; strings.TrimSpace(name) != "" {
		return name
	}
	return "Account " + accountID
}
