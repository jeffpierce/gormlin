package review

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// gitFixture runs git as a person would in a test's own repository. The host's
// runner refuses commands the host has no use for, such as init and commit.
func gitFixture(ctx context.Context, root string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...).CombinedOutput()
	if err != nil {
		err = fmt.Errorf("git %v: %w: %s", args, err, out)
	}
	return strings.TrimSpace(string(out)), err
}
