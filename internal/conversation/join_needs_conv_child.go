package conversation

import (
	"fmt"
)

// Everything here is state that another conversation leaf owns and that the
// child/orphan/worker files used to read with their own SQL. Each stub fails
// at the point of cause; the join replaces it with a call into the owner's
// new home (transcript lines, in-process dispatch state, rollover state).

func joinNeeds(what string) error {
	return fmt.Errorf("conv-child join needed: %s", what)
}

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
