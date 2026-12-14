package conversation

import (
	"testing"
)

func TestRolloverWorkspaceRetryPreservesIndependentEdit(t *testing.T) {
	s, _, to := rehomeFixture(t)
	_ = s
	wanted := workspaceEntry{Path: "original", Revision: 1}
	attempt := &rolloverSetupFactAttempt{workspaceID: to.ConversationID, workspace: &wanted}
	changed := workspaceEntry{Path: "changed", Revision: 2}
	if err := hub.setWorkspace(to.ConversationID, changed); err != nil {
		t.Fatal(err)
	}
	if err := retryRolloverWorkspace(attempt); err == nil {
		t.Fatal("replaced an independent workspace edit")
	}
	got, err := hub.workspaceOf(to.ConversationID)
	if err != nil || got != changed {
		t.Fatalf("workspace = %+v, error = %v", got, err)
	}
}
