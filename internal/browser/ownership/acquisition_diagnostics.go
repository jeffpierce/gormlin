package ownership

import (
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) refusal(actor seam.BrowserActor, s seam.BrowserOwnership, eligibleAfter time.Time, reason, message string) error {
	a.log.Warn("browser ownership acquisition refused", "module", "browser", "operation_id", actor.OperationID,
		"target_id", a.target, "generation", a.generation, "revision", s.Revision,
		"state", s.State, "cause", s.Cause, "receipt_id", s.ReceiptID,
		"changed_at", s.ChangedAt, "eligible_after", eligibleAfter, "accepted_at", actor.AcceptedAt,
		"reason", reason)
	detail := fmt.Sprintf(" (state %s, revision %d, receipt %s)", s.State, s.Revision, s.ReceiptID)
	if s.ChangedAt != nil {
		detail = fmt.Sprintf(" (cause %s, changed at %s, receipt %s, revision %d)", s.Cause, s.ChangedAt.UTC().Format(time.RFC3339Nano), s.ReceiptID, s.Revision)
	}
	return fmt.Errorf("browser ownership: %s%s", message, detail)
}
