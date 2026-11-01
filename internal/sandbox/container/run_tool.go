package container

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// toolTimeout bounds every runtime CLI probe (version, image inspect, kill).
const toolTimeout = 10 * time.Second

// runTool runs one short runtime CLI command and returns its stdout. A
// failure carries the first line of stderr as the cause.
func runTool(ctx context.Context, path string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = os.Environ()
	hideWindow(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%s %s did not finish within %s", path, args[0], toolTimeout)
		}
		if line := firstLine(stderr.String()); line != "" {
			return nil, fmt.Errorf("%s %s: %s", path, args[0], line)
		}
		return nil, fmt.Errorf("%s %s: %w", path, args[0], err)
	}
	return stdout.Bytes(), nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(line)
}
