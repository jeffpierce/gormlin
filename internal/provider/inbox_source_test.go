package provider

import (
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestHostContextNamesOnlyAssignedWorktree(t *testing.T) {
	req := seam.DispatchRequest{WorkspaceRoot: "/repo"}
	if got := HostContextInstructions(req); got != "" {
		t.Fatalf("ordinary workspace got worktree instructions: %q", got)
	}
	for _, root := range []string{`C:\work trees\first\command-aaaa-a1`, `C:\work trees\second\command-bbbb-a1`} {
		req.AssignedWorktree = root
		got := HostContextInstructions(req)
		if !strings.Contains(got, strconv.Quote(root)) || strings.Contains(got, req.WorkspaceRoot) {
			t.Fatalf("wrong checkout in host instructions: %q", got)
		}
	}
}

// A Project worker in a linked worktree is told once, and the same way, that it
// cannot commit.
func TestHostContextAsksOnlyForCommitsTheWorkerCanMake(t *testing.T) {
	req := seam.DispatchRequest{AssignedWorktree: "/repo/tree"}
	if got := HostContextInstructions(req); !strings.Contains(got, "commits on its branch") {
		t.Errorf("a Full worker is not told to commit: %q", got)
	}
	req.PermissionTier.Tier = seam.PermissionTierProject
	req.ProjectReadBoundary = &seam.ProjectReadBoundary{Root: "/repo/tree", SharedGit: "/repo/.git"}
	got := HostContextInstructions(req)
	if strings.Contains(got, "commits on its branch") || !strings.Contains(got, "you cannot commit in Project mode") {
		t.Errorf("a Project worker is asked for commits it cannot make: %q", got)
	}
	if strings.Contains(got, "account privileges") || !strings.Contains(got, "needs Full mode") {
		t.Errorf("the Project tier is described wrongly: %q", got)
	}
}

func TestHostContextInstructionsWithoutChatRequireActualGoalControlEvents(t *testing.T) {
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
	if got := HostContextInstructions(withHistory); !strings.Contains(got, "history, not new commands") {
		t.Fatal("actual retained lifecycle events lost their host instruction boundary")
	}
}

func TestGoalPromptHostChannels(t *testing.T) {
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{ExecutionMode: seam.ExecutionModeOrdinary}, GoalInstructions: "active goal"}
	if opening, closing := SplitHostContextInstructions(req); opening != "" || closing != "" || HostContextInstructions(req) != "" {
		t.Fatal("ordinary goal escaped into host instructions")
	}
	req.Binding.ExecutionMode = seam.ExecutionModeNativeAgent
	if HostContextInstructions(req) != req.GoalInstructions {
		t.Fatal("native thread lost its goal")
	}
}
