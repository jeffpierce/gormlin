package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type refusedBeforeAdmission interface {
	RefusedBeforeAdmission(seam.OpaqueID) error
}

// inboxStartRefusedBeforeAdmission reports whether a queued batch's send was
// refused by the journal before its admission was entered, and if so clears
// the marks placed before route selection. The journal names an admission it
// entered with InboxStartAdmissionUnsettledError; any other refusal happened
// before a write, so the batch is not held for reconciliation: it stays
// queued and the next gathering sends it.
func (a *Authority) inboxStartRefusedBeforeAdmission(ctx context.Context, hold seam.InboxStartHold, operation seam.OpaqueID, admissionErr error) bool {
	var entered *seam.InboxStartAdmissionUnsettledError
	if hold == nil || errors.As(admissionErr, &entered) {
		return false
	}
	owner, ok := hold.(refusedBeforeAdmission)
	state, _ := ctx.Value(messageReservationKey{}).(*messageReservationState)
	if !ok || state == nil || state.reservation == nil || state.operation != operation {
		return false
	}
	command, ok := state.reservation.(refusedBeforeAdmission)
	if !ok || owner.RefusedBeforeAdmission(operation) != nil {
		return false
	}
	if err := command.RefusedBeforeAdmission(operation); err != nil {
		a.log.Warn("message: refused inbox command kept its reservation", "module", "message", "operation_id", operation,
			"cause_type", typedCauseType(err), "effect", "the queued batch is released; this command id is not reused")
	}
	a.log.Info("message: inbox admission refused before entry", "module", "message", "receipt", true, "operation_id", operation,
		"cause_type", typedCauseType(admissionErr), "effect", "the queued batch stays queued and is gathered again")
	return true
}
