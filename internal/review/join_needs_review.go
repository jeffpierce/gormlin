package review

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Everything below is state review used to read straight out of other
// packages' ledger tables. Those tables are gone and the owners (dag,
// conversation) are other leaves, so each need is a compile-clean stub that
// fails at the point of cause naming what the join must supply.

func joinNeeds(what string) error { return fmt.Errorf("review join needed: %s", what) }

// joinTaskTitle: the title of a DAG task's spec, "" when the task is gone
// (was dag_tasks.spec_json $.title).
func joinTaskTitle(_ context.Context, _, _ seam.OpaqueID) (string, error) {
	return "", joinNeeds("dag: title of a task by run id and task id")
}

// joinDispatchEvidence: the accepted receipt, accepted origin and endpoint of a
// dispatched operation (was dispatch_intents accepted_json/origin_json).
func joinDispatchEvidence(_ context.Context, _ seam.OpaqueID) (seam.Accepted, *seam.AcceptedOrigin, seam.SurfaceEndpoint, error) {
	return seam.Accepted{}, nil, seam.SurfaceEndpoint{}, joinNeeds("conversation: accepted receipt, origin and endpoint of an operation id")
}

// joinToolStarted: whether the operation's transcript retains a tool.started
// frame for the tool call id (was conversation_frames).
func joinToolStarted(_ context.Context, _ seam.OpaqueID, _ string) (bool, error) {
	return false, joinNeeds("conversation: whether an operation retains a tool.started frame for a tool call id")
}

// joinWorkOriginSelection: the binding or route-model selection a work origin
// was accepted with (was work_origins.accepted_command_json).
func joinWorkOriginSelection(_ context.Context, _ seam.OpaqueID) (seam.WorkBindingIntent, *seam.RouteModelCoordinate, error) {
	return seam.WorkBindingIntent{}, nil, joinNeeds("conversation: accepted binding/route-model selection of a work origin")
}

// joinHeadRetained: whether the conversation still has exactly this head,
// generation and standing agent (was conversation_heads join conversations).
func joinHeadRetained(_ context.Context, _ seam.ConversationCoordinate) (bool, error) {
	return false, joinNeeds("conversation: whether a conversation coordinate (head, generation, agent) is still current")
}
