package codex

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/sandbox"
)

// gitEnvironment gives git in Codex's Project commands the settings Gormlin's
// own Project commands keep, and grants the one file that holds them. Git
// stops when the user's own configuration exists but cannot be read, and that
// file stays closed because it can hold sign-ins. Codex merges the "set" table
// with the user's own shell_environment_policy, key by key.
func (p *projectThreadPolicy) gitEnvironment(filesystem map[string]any) map[string]string {
	path, err := "", error(nil)
	if cache, cacheErr := os.UserCacheDir(); cacheErr != nil {
		err = cacheErr
	} else {
		path, err = sandbox.NativeGitConfig(filepath.Join(cache, "gormlin-runtimes", "git"))
	}
	cause := ""
	if err != nil {
		cause = err.Error()
	} else if !literalCodexPath(path) {
		path, cause = "", "path cannot be encoded as a literal Codex filesystem rule"
	}
	p.gitConfig = path
	if path == "" {
		p.gitConfig = os.DevNull
	} else {
		filesystem[path] = "read"
	}
	if cause != "" {
		p.log.Warn("Codex Project git settings incomplete", "cause", cause, "git_config", p.gitConfig,
			"effect", "git runs, but without the operator's newest name, e-mail and line-ending settings")
	}
	return map[string]string{"GIT_CONFIG_GLOBAL": p.gitConfig, "GIT_TERMINAL_PROMPT": "0"}
}

// literalCodexPath reports whether Codex takes path as itself: it reads these
// characters as a glob in an absolute filesystem rule.
func literalCodexPath(path string) bool {
	return !strings.ContainsAny(strings.TrimPrefix(path, `\\?\`), "*?[]")
}
