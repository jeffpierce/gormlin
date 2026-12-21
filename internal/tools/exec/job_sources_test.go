package exec

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// testJobSources qualifies every producer to one complete parent, as the
// host's source authority does for an accepted turn: a background exec job
// owes its result to that parent.
type testJobSources struct{}

func (testJobSources) QualifyJobProducer(_ context.Context, p seam.JobProducer) (seam.JobProducer, seam.JobParent, error) {
	return p, seam.JobParent{OperationID: "operation", CommandID: "command", UsageAttemptID: "usage",
		Conversation:   seam.ConversationCoordinate{ConversationID: "conversation", StandingAgentID: "agent"},
		Binding:        seam.WorkBindingIntent{ModelBindingID: "binding"},
		ConfigRevision: seam.ConfigRevisionInt(1)}, nil
}

func (testJobSources) QualifyJobActor(_ context.Context, actor seam.JobControlActor) (seam.JobControlActor, error) {
	return actor, nil
}
