package conversation

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// dispatchIntentView is what the orphan and worker files read of a dispatch.
type dispatchIntentView struct {
	ConversationID     string
	ExpectedHeadID     string
	ExpectedGeneration int
	State              string
	Active             bool
	OriginJSON         string
	AcceptedJSON       string
	CommandJSON        string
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
