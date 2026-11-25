package ownership

import (
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// refusal writes the receipt for a refused acquisition and returns its error.
// attrs carry the decision's own inputs (the grant order for a grant refusal).
func (a *Authority) refusal(actor seam.BrowserActor, s seam.BrowserOwnership, reason, message string, attrs ...any) error {
	fields := []any{"module", "browser", "receipt", true, "operation_id", actor.OperationID,
		"target_id", a.target, "generation", a.generation, "revision", s.Revision,
		"state", s.State, "cause", s.Cause, "changed_at", s.ChangedAt, "reason", reason}
	a.log.Info("browser ownership acquisition refused", append(fields, attrs...)...)
	detail := fmt.Sprintf(" (state %s, revision %d)", s.State, s.Revision)
	if s.ChangedAt != nil {
		detail = fmt.Sprintf(" (cause %s, changed at %s, revision %d)", s.Cause, s.ChangedAt.UTC().Format(time.RFC3339Nano), s.Revision)
	}
	return fmt.Errorf("browser ownership: %s%s", message, detail)
}
