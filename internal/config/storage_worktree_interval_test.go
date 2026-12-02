package config

import (
	"strings"
	"testing"
)

func TestWorktreeIntervalRefusalExplainsStartupOnly(t *testing.T) {
	settings := DefaultStorageSettings()
	settings.WorktreeCleanupEveryHours = -1
	problems := ValidateStorageSettings(settings)
	if len(problems) != 1 || problems[0].Field != "worktree_cleanup_every_hours" || !strings.Contains(problems[0].Message, "0 for startup only") {
		t.Fatalf("worktree interval refusal = %#v", problems)
	}
}
