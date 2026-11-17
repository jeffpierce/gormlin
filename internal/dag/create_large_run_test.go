package dag

import (
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A run has as many tasks and dependencies as its work needs: a 150-task run
// in which every task after the first three depends on three earlier ones is
// accepted, and an empty run is still refused.
func TestARunMayHaveAsManyTasksAsItsWorkNeeds(t *testing.T) {
	cmd := seam.DAGCreateCommand{CommandID: "create", ExpectedHeadID: "head", ParentBindingID: "binding"}
	cmd.AttachmentID, cmd.ConversationID = "attachment", "conversation"
	cmd.Definition.Title = "large run"
	for i := range 150 {
		task := seam.DAGTaskSpec{Key: fmt.Sprintf("task-%03d", i), Title: fmt.Sprintf("Task %d", i),
			StandingAgentID: "agent", ModelBindingID: "binding", Instructions: "do the work"}
		for back := 1; back <= 3 && i-back >= 0; back++ {
			task.DependsOn = append(task.DependsOn, fmt.Sprintf("task-%03d", i-back))
		}
		cmd.Definition.Tasks = append(cmd.Definition.Tasks, task)
	}
	if err := validateCreate(cmd); err != nil {
		t.Fatalf("a 150-task run was refused: %v", err)
	}
	cmd.Definition.Tasks = nil
	if err := validateCreate(cmd); err == nil {
		t.Fatal("a run with no tasks was accepted")
	}
}
