package providerhost

// Recorded Codex location. Ported from quarry gormlin-app
// internal/provider/codex/resolve.go:44-53,68-118 at db473fe (resolveBinary's
// config tier, codexCLIPathFromConfig, unquoteTOML). Port note: the quarry
// returned an error string; this host returns a candidate for the same
// pinnable check every other candidate gets, and logs the source so "why did
// this resolve?" is answered by the log, not this file.
//
// Why this tier exists (measured on Jeff's machine 2026-09-04, gormlin:663):
// the Codex app installs its CLI at a content-addressed directory
// (%LOCALAPPDATA%\OpenAI\Codex\bin\<hash>\codex.exe) whose name changes with
// every update, and puts NOTHING on PATH. The CLI records its own location in
// ~/.codex/config.toml as CODEX_CLI_PATH, nested inside the
// [mcp_servers.node_repl.env] table, not at the top level. A proper TOML read
// asking for the top-level key finds nothing. So this is a line scan, on
// purpose: it finds the assignment wherever the app chooses to put it.
//
// Machine-fact read only: the value is a path. No other line of config.toml
// reaches a log, a reply, or an error. Nothing is launched.

import (
	"bufio"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

const (
	codexConfigDir      = ".codex"
	codexConfigFile     = "config.toml"
	codexCLIPathKey     = "CODEX_CLI_PATH"
	codexConfigLineMax  = 1 << 20
	codexConfigScanInit = 64 << 10
)

// recordedCodexCandidate returns the path the Codex CLI or the operator's
// environment recorded for the executable, in this order: the CODEX_CLI_PATH
// environment variable (by name), then ~/.codex/config.toml. The second return
// names the source for the candidate log. An empty path means nothing recorded.
func recordedCodexCandidate() (string, string) {
	if value := strings.TrimSpace(os.Getenv(codexCLIPathKey)); value != "" {
		return strings.Trim(value, `"'`), "env:" + codexCLIPathKey
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", ""
	}
	cfg := filepath.Join(home, codexConfigDir, codexConfigFile)
	if value, ok := codexCLIPathFromConfig(cfg); ok {
		return value, "config:" + cfg
	}
	return "", ""
}

// locateRecordedCodex runs the recorded tier ahead of the directory walk. It
// counts as one candidate when a recorded path exists, and logs it with the
// same fields as a walked candidate plus its source.
func locateRecordedCodex(log *slog.Logger, operationID string) (string, bool) {
	candidate, source := recordedCodexCandidate()
	if candidate == "" {
		return "", false
	}
	resolved, ok := pinnableCodexPath(candidate)
	reason := codexResolvedExecutable
	if !ok {
		reason = codexUnresolvedFile
	}
	log.Debug("codex location candidate", "module", "providerhost", "operation_id", operationID,
		"candidate", candidate, "resolved", resolved, "pinnable", ok, "reason", string(reason), "source", source)
	return resolved, true
}

// codexCLIPathFromConfig extracts CODEX_CLI_PATH from a codex config.toml by
// scanning every non-comment line for the assignment (see the file comment).
func codexCLIPathFromConfig(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, codexConfigScanInit), codexConfigLineMax)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != codexCLIPathKey {
			continue
		}
		if v, ok := unquoteTOML(strings.TrimSpace(val)); ok {
			return v, true
		}
	}
	return "", false
}

// unquoteTOML handles the two string forms this key is written in. A literal
// string ('...') has no escape processing, which is why the Codex app uses it
// for a Windows path; a basic string ("...") doubles backslashes, so halve them.
func unquoteTOML(s string) (string, bool) {
	switch {
	case len(s) >= 2 && strings.HasPrefix(s, "'") && strings.HasSuffix(s, "'"):
		return s[1 : len(s)-1], true
	case len(s) >= 2 && strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`):
		return strings.ReplaceAll(s[1:len(s)-1], `\\`, `\`), true
	}
	return "", false
}
