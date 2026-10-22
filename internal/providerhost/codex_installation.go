package providerhost

import (
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
)

const (
	codexInstallConfigProvenance = "config:CODEX_CLI_PATH"
	codexInstallEnvProvenance    = "env:CODEX_CLI_PATH"
	codexInstallObservedVersion  = "managed_install_modification"
)

// resolveCodexInstallation resolves a stable installation identity to the
// executable that can be used now. Entrypoints keep their selected locator and
// are followed on every call. Desktop installations are bounded to their saved
// bin root, even when config, environment, or sibling versions name other paths.
func resolveCodexInstallation(selection providerconfig.NativeInstallation, log *slog.Logger, operationID string) codexSearch {
	if log == nil {
		log = slog.Default()
	}
	result := codexSearch{Completed: true, AppBundleChecked: runtime.GOOS == "darwin"}
	if err := selection.Validate(); err != nil {
		log.Debug("codex installation selection rejected", "module", "providerhost", "operation_id", operationID,
			"kind", selection.Kind, "path", selection.Path, "cause", err.Error())
		return result
	}
	if !filepath.IsAbs(selection.Path) {
		log.Debug("codex installation selection rejected", "module", "providerhost", "operation_id", operationID,
			"kind", selection.Kind, "path", selection.Path, "cause", "installation path must be absolute")
		return result
	}
	result.Installation = selection
	if selection.Kind == providerconfig.InstallationEntrypoint {
		path := selection.Path
		if runtime.GOOS == "darwin" {
			if inner, ok := codexAppBundleExecutable(path); ok {
				path = inner
			}
		}
		resolved, reason := resolveCodexCandidate(path)
		result.Candidates = 1
		result.Path = resolved
		log.Debug("codex installation entrypoint resolved", "module", "providerhost", "operation_id", operationID,
			"installation", selection.Path, "candidate", path, "resolved", resolved,
			"pinnable", resolved != "", "reason", string(reason), "provenance", "selected_entrypoint")
		return logCodexSearch(log, operationID, result)
	}

	root := filepath.Clean(selection.Path)
	if candidate, source := managedRecordedCandidate(root); candidate != "" {
		result.Candidates++
		resolved, reason := resolveCodexCandidate(candidate)
		log.Debug("codex managed installation candidate", "module", "providerhost", "operation_id", operationID,
			"installation_root", root, "candidate", candidate, "resolved", resolved,
			"pinnable", resolved != "", "reason", string(reason), "provenance", source)
		if resolved != "" {
			result.Path = resolved
			return logCodexSearch(log, operationID, result)
		}
	}

	candidate, modified, ok := newestManagedCodexVersion(root)
	if ok {
		result.Candidates++
		resolved, reason := resolveCodexCandidate(candidate)
		log.Debug("codex managed installation selected by modification", "module", "providerhost", "operation_id", operationID,
			"installation_root", root, "candidate", candidate, "modified", modified.ModTime().UTC().Format("2006-01-02T15:04:05.999999999Z"),
			"resolved", resolved, "pinnable", resolved != "", "reason", string(reason),
			"provenance", codexInstallObservedVersion, "selection_basis", "version_directory_modification_time")
		if resolved != "" {
			result.Path = resolved
		}
	}
	return logCodexSearch(log, operationID, result)
}

// managedRecordedCandidate checks the current config before the process
// environment. A value only wins when it names a pinnable executable directly
// beneath one version directory in this installation's bin root.
func managedRecordedCandidate(root string) (string, string) {
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		if configured, ok := codexCLIPathFromConfig(filepath.Join(home, codexConfigDir, codexConfigFile)); ok {
			if candidate, ok := managedCandidateInRoot(root, configured); ok {
				return candidate, codexInstallConfigProvenance
			}
		}
	}
	if value := strings.TrimSpace(os.Getenv(codexCLIPathKey)); value != "" {
		if candidate, ok := managedCandidateInRoot(root, strings.Trim(value, `"'`)); ok {
			return candidate, codexInstallEnvProvenance
		}
	}
	return "", ""
}

func managedCandidateInRoot(root, path string) (string, bool) {
	if !filepath.IsAbs(path) {
		return "", false
	}
	path = filepath.Clean(path)
	rel, err := filepath.Rel(root, path)
	if err != nil || filepath.IsAbs(rel) || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) != 2 || parts[0] == "" || !strings.EqualFold(parts[1], "codex.exe") {
		return "", false
	}
	resolved, reason := resolveCodexCandidate(path)
	return resolved, resolved != "" && reason != codexUnresolvedFile
}

// recordedManagedCodexInstallation lets current config identify the stable
// desktop install before a process environment that may have frozen an old
// version. Environment is a fallback locator only when config has no managed
// installation path.
func recordedManagedCodexInstallation() (providerconfig.NativeInstallation, bool) {
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		if configured, ok := codexCLIPathFromConfig(filepath.Join(home, codexConfigDir, codexConfigFile)); ok {
			installation := providerconfig.CodexInstallationForPath(configured)
			if installation.Kind == providerconfig.InstallationCodexDesktop {
				return installation, true
			}
		}
	}
	if value := strings.TrimSpace(os.Getenv(codexCLIPathKey)); value != "" {
		installation := providerconfig.CodexInstallationForPath(strings.Trim(value, `"'`))
		if installation.Kind == providerconfig.InstallationCodexDesktop {
			return installation, true
		}
	}
	return providerconfig.NativeInstallation{}, false
}

// newestManagedCodexVersion uses filesystem modification observations rather
// than content-addressed directory names. Ties choose the first sorted entry,
// making repeated observations stable without treating hashes as versions.
func newestManagedCodexVersion(root string) (string, os.FileInfo, bool) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", nil, false
	}
	var selected string
	var selectedInfo os.FileInfo
	for i, entry := range entries {
		if i >= codexSiblingEntryLimit {
			break
		}
		if !entry.IsDir() {
			continue
		}
		directory := filepath.Join(root, entry.Name())
		info, err := os.Stat(directory)
		if err != nil || !info.IsDir() {
			continue
		}
		candidate := filepath.Join(directory, "codex.exe")
		if resolved, _ := resolveCodexCandidate(candidate); resolved == "" {
			continue
		}
		if selectedInfo == nil || info.ModTime().After(selectedInfo.ModTime()) {
			selected, selectedInfo = candidate, info
		}
	}
	return selected, selectedInfo, selectedInfo != nil
}
