package provider

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestHostContextInstructionsRequireActualGoalControlEvents(t *testing.T) {
	base := seam.DispatchRequest{SourceTrustInstructions: InboxSourceTrustInstructions()}
	emptyHistory := base
	emptyHistory.HostGoalControlHistory = map[seam.OpaqueID][]seam.GoalControlEvent{"old-operation": nil}
	if got := HostContextInstructions(emptyHistory); strings.Contains(got, "GORMLIN_HOST_CONTROL") {
		t.Fatal("empty retained history changed the provider instruction prefix")
	}

	withHistory := base
	withHistory.HostGoalControlHistory = map[seam.OpaqueID][]seam.GoalControlEvent{
		"old-operation": {{Kind: seam.GoalControlResumed}},
	}
	if got := HostContextInstructions(withHistory); !strings.Contains(got, "historical_operation") {
		t.Fatal("actual retained lifecycle events lost their host instruction boundary")
	}
}
