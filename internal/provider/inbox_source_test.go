package provider

import (
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestHostContextNamesOnlyAssignedWorktree(t *testing.T) {
	grant := &seam.OperatorGrantSnapshot{WorkspaceRoot: "/repo"}
	req := seam.DispatchRequest{Command: seam.SendCommand{OperatorGrant: grant}}
	if got := HostContextInstructions(req); got != "" {
		t.Fatalf("ordinary workspace got worktree instructions: %q", got)
	}
	for _, root := range []string{`C:\work trees\first\command-aaaa-a1`, `C:\work trees\second\command-bbbb-a1`} {
		grant.ExecutionWorkspaceRoot = root
		got := HostContextInstructions(req)
		if !strings.Contains(got, strconv.Quote(root)) || strings.Contains(got, grant.WorkspaceRoot) {
			t.Fatalf("wrong checkout in host instructions: %q", got)
		}
	}
}

func TestHostContextInstructionsRequireActualGoalControlEvents(t *testing.T) {
	base := seam.DispatchRequest{}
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
