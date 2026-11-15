package ms365mcp

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// The pinned lock includes mandatory Azure packages requiring >=22.0.0.
// npm's engine-strict check also enforces every transitive constraint at install.
const minimumNodeMajor = 22

func checkNodeVersion(node string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res := runChild(ctx, "", node, []string{"--version"}, helperEnv())
	if res.err != nil {
		return fmt.Errorf("node_version_unavailable: cannot verify Node.js 22 or newer: %w", res.err)
	}
	if res.exit != 0 || res.truncated {
		return fmt.Errorf("node_version_unavailable: cannot verify Node.js 22 or newer (exit %d); check the Node.js executable on PATH", res.exit)
	}
	version := strings.TrimSpace(res.stdout)
	parts := strings.Split(strings.TrimPrefix(version, "v"), ".")
	if len(parts) != 3 {
		return fmt.Errorf("node_version_unavailable: expected a stable Node.js version; install Node.js 22 or newer")
	}
	var numbers [3]int
	for i, part := range parts {
		if part == "" || strings.Trim(part, "0123456789") != "" {
			return fmt.Errorf("node_version_unsupported: install a stable Node.js 22 or newer")
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return fmt.Errorf("node_version_unavailable: Node.js version cannot be read")
		}
		numbers[i] = n
	}
	if numbers[0] < minimumNodeMajor {
		return fmt.Errorf("node_version_unsupported: found Node.js %s; the pinned Microsoft 365 server requires Node.js 22 or newer", version)
	}
	return nil
}
