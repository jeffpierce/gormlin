package credentialauthority

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Report only the failing operation and non-secret identity. A prepared mutation
// is provisional, so this never emits a successful durable receipt.
func (a *Authority) logPreparedMutationFailure(p *PreparedCredential, action, command string, err error) {
	cause := fmt.Sprintf("%T", err)
	code := ""
	var typed seam.TypedError
	if errors.As(err, &typed) {
		cause = safeLogID(typed.UnderlyingCause.Type)
		code = string(typed.Code)
	}
	a.log.Info("prepared credential mutation rejected", "receipt", true,
		"action", action, "command_id", safeLogID(command),
		"credential_reference_id", safeLogID(p.plan.Target.ReferenceID),
		"source_id", safeLogID(p.plan.Target.SourceID),
		"account_id", safeLogID(p.plan.Target.AccountID),
		"config_revision", safeLogID(p.plan.ConfigRevision.String()),
		"source_revision", p.sourceAfter.Revision,
		"reference_revision", p.referenceAfter.Revision,
		"generation", p.generation, "error_code", code, "cause_type", cause)
}
