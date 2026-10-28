package conversation

import (
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Wave B conv-work: reads of state owned by other conversation leaves (the
// principal, dispatches and operations, rollovers, heads, live control,
// attachments). Each helper names what the join must provide in process; none
// of them guesses a value. The join replaces each body with the owner's reader.

func joinMissing(what string) error {
	return fmt.Errorf("conversation: join needs %s (wave B conv-work)", what)
}

// joinDispatchRecord is the in-process dispatch an invocation belongs to.
type joinDispatchRecord struct {
	State           string
	Active          bool
	EffectStartedAt *time.Time
	TerminalAt      *time.Time
	Origin          *seam.AcceptedOrigin
	Endpoint        seam.SurfaceEndpoint
	Command         seam.SendCommand
}
