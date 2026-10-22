package providerhost

import "log/slog"

// FindCodexExecutable exposes the same host resolver to compatibility callers.
// Credential homes select accounts, never a separate executable search policy.
func FindCodexExecutable(log *slog.Logger, operationID string) (string, bool) {
	result := locateCodexExecutable(log, operationID)
	return result.Path, result.Path != ""
}
