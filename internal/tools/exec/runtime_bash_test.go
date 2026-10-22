package exec

import (
	"strings"
	"testing"
)

func TestGitExecPathProbeUsesScrubbedEnvironment(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "do-not-inherit-this-value")
	command := gitExecPathCommand()
	if command.Env == nil {
		t.Fatal("git --exec-path probe inherited the process environment")
	}
	for _, entry := range command.Env {
		name, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(name, "OPENAI_API_KEY") {
			t.Fatal("git --exec-path probe environment contains a provider credential")
		}
	}
}
