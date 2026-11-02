package bridge

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestContextStatusProjectionContainsMetadataOnly(t *testing.T) {
	value := seam.ContextRollover{
		CommandID: "rollover-1", Phase: "completed", Cause: "safe cause",
		Predecessor:      seam.ConversationCoordinate{ConversationID: "before", StandingAgentID: "agent", HeadID: "head-1", Generation: 2},
		Successor:        &seam.ConversationCoordinate{ConversationID: "after", StandingAgentID: "agent", HeadID: "head-2", Generation: 0},
		SessionMemoryRef: "sessions:42", HandoffMemoryRef: "handoff:43",
		PreparedSession: "secret-session-body", PreparedHandoff: "secret-handoff-body", Bootstrap: "secret-bootstrap-body",
	}
	projection := projectContextRollover(value)
	encoded, err := json.Marshal(seam.ContextStatusReply{Rollover: projection, PredecessorRollover: projection})
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"secret-session-body", "secret-handoff-body", "secret-bootstrap-body", "prepared_session", "prepared_handoff", "bootstrap"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("context status leaked internal handoff material %q: %s", secret, encoded)
		}
	}
	for _, fact := range []string{"completed", "safe cause", "before", "after", "sessions:42", "handoff:43", "predecessor_rollover"} {
		if !strings.Contains(string(encoded), fact) {
			t.Fatalf("context status omitted %q: %s", fact, encoded)
		}
	}
}

func TestContextStatusIsQueryOnlyAndRouted(t *testing.T) {
	if !KnownSchema(KindQuery, SchemaContextStatus) || !KnownSchema(KindReply, SchemaContextStatus) || KnownSchema(KindCommand, SchemaContextStatus) {
		t.Fatal("context status must be a routed query with correlated reply only")
	}
	if (&Router{}).routeFor(SchemaContextStatus) == nil {
		t.Fatal("context status query has no route")
	}
}
