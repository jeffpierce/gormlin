package goals

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type goalReadCapture struct{ query seam.GoalReadQuery }

func (r *goalReadCapture) ReadGoal(_ context.Context, q seam.GoalReadQuery) (seam.GoalReadReply, error) {
	r.query = q
	return seam.GoalReadReply{Projection: q.Projection, Goals: []seam.GoalView{{GoalID: "g", State: seam.GoalStopped, HistoryOmitted: q.Projection == seam.GoalReadCurrent}}}, nil
}
func (*goalReadCapture) ApplyGoal(context.Context, seam.GoalCommand, seam.GoalCommandContext) (seam.GoalReceipt, error) {
	return seam.GoalReceipt{}, nil
}

func TestGoalToolReadUsesCurrentConversationAndExplicitLegacyScope(t *testing.T) {
	for _, fixture := range []struct {
		arguments    string
		projection   seam.GoalReadProjection
		conversation seam.OpaqueID
	}{
		{`{"action":"read","limit":1}`, seam.GoalReadCurrent, "conversation-1"},
		{`{"action":"read","scope":"agent","view":"detail"}`, seam.GoalReadDetail, ""},
		{`{"action":"read","goal_id":"g"}`, seam.GoalReadCurrent, ""},
	} {
		reader, exec := &goalReadCapture{}, toolContext()
		exec.GoalAuthority = reader
		result, err := Handler()(tools.WithExecutionContext(context.Background(), exec), tools.ToolCall{ID: "read", Arguments: json.RawMessage(fixture.arguments)})
		if err != nil || result.IsError || reader.query.Projection != fixture.projection || reader.query.ConversationID != fixture.conversation || reader.query.PrincipalID != "principal-1" || reader.query.StandingAgentID != "agent-1" {
			t.Fatalf("goal read wire/scope: %#v, %v", reader.query, err)
		}
		if fixture.projection == seam.GoalReadCurrent && !strings.Contains(result.Content, `"history_omitted":true`) {
			t.Fatal("tool result failed to distinguish unread history")
		}
	}
}
