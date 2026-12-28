package ownership

import (
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// refusal writes the receipt for a refused acquisition and returns its error.
func (a *Authority) refusal(actor seam.BrowserActor, s seam.BrowserOwnership, reason, message string) error {
	a.log.Info("browser ownership acquisition refused", "module", "browser", "receipt", true, "operation_id", actor.OperationID,
		"target_id", a.target, "generation", a.generation, "revision", s.Revision,
		"state", s.State, "cause", s.Cause, "changed_at", s.ChangedAt, "reason", reason)
	detail := fmt.Sprintf(" (state %s, revision %d)", s.State, s.Revision)
	if s.ChangedAt != nil {
		detail = fmt.Sprintf(" (cause %s, changed at %s, revision %d)", s.Cause, s.ChangedAt.UTC().Format(time.RFC3339Nano), s.Revision)
	}
	return fmt.Errorf("browser ownership: %s%s", message, detail)
}
