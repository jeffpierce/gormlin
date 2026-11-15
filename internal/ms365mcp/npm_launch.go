package ms365mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// npmLaunch bypasses Windows' batch wrapper using its adjacent npm CLI and
// the already version-checked Node. Paths and arguments remain separate argv
// entries; no shell quoting or interpretation is involved.
func npmLaunch(tc toolchain, platform string, args []string) (string, []string, error) {
	ext := strings.ToLower(filepath.Ext(tc.npm))
	if platform != "windows" || (ext != ".cmd" && ext != ".bat") {
		return tc.npm, args, nil
	}
	cli := filepath.Join(filepath.Dir(tc.npm), "node_modules", "npm", "bin", "npm-cli.js")
	info, err := os.Stat(cli)
	if err != nil || info.IsDir() {
		return "", nil, fmt.Errorf("npm_cli_not_found: Windows npm wrapper %q needs its adjacent node_modules/npm/bin/npm-cli.js; repair the Node.js installation", tc.npm)
	}
	return tc.node, append([]string{cli}, args...), nil
}
