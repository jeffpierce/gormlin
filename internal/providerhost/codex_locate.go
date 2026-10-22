package providerhost

// Known Codex location search. The 2026-09-21 ruling recorded in
// contracts/catalog/provider-native-enrollment.v1.md ("Known-location search and
// operator override") authorizes exactly what this file does: the host walks its
// own fixed per-OS location list, PATH included, resolves a wrapper to the
// executable behind it, and reports one resolved absolute path.
//
// This is a machine-fact read. It resolves paths only: no candidate is launched,
// no native authentication file is read, and no wrapper's contents reach a log
// line, a reply, or an error. Only a resolved path candidate leaves this file.
// Nothing here pins anything; enrollment pins.

import (
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	codexSearchDirectoryLimit = 192
	codexSearchCandidateLimit = 64
	codexWrapperReadLimit     = 64 << 10
	codexWrapperTargetLimit   = 8
	codexSiblingEntryLimit    = 256
)

// codexResolution says what happened to one candidate, so the candidate log
// answers "why did this not resolve?" without anyone reading this source.
type codexResolution string

const (
	codexResolvedExecutable   codexResolution = "executable"
	codexResolvedWrapper      codexResolution = "wrapper-target"
	codexUnresolvedWrapper    codexResolution = "wrapper-target-unresolved"
	codexUnresolvedExtension  codexResolution = "extension-unsupported"
	codexUnresolvedFile       codexResolution = "not-a-regular-file"
	codexUnresolvedPermission codexResolution = "not-executable"
	codexUnresolvedLink       codexResolution = "symlink-unresolvable"
)

// codexSearch is the outcome of one location search. Completed false means the
// search could not be performed at all, which is not-checked with
// observation-unavailable — never an assumed absent. Completed true with an
// empty Path is a completed search that resolved nothing, which is absent.
type codexSearch struct {
	Path             string
	Installation     providerconfig.NativeInstallation
	Candidates       int
	Directories      int
	Completed        bool
	AppBundleChecked bool
}

// locateCodexExecutable walks the fixed per-OS list and returns the first
// candidate it could resolve to a pinnable absolute path, plus the counts the
// contract's diagnostics require. It logs the candidate list and the result; it
// never logs a directory listing or any file's contents.
func locateCodexExecutable(log *slog.Logger, operationID string) codexSearch {
	if log == nil {
		log = slog.Default()
	}
	directories := codexSearchDirectories()
	result := codexSearch{Directories: len(directories), AppBundleChecked: runtime.GOOS == "darwin"}
	// Recorded tier first: what the CLI or the environment wrote down beats a
	// walk, because the Codex app's install directory is content-addressed and
	// is on nobody's PATH (codex_locate_recorded.go).
	if selection, recorded := recordedManagedCodexInstallation(); recorded {
		resolved := resolveCodexInstallation(selection, log, operationID)
		result.Candidates += resolved.Candidates
		result.Completed = resolved.Completed
		result.Installation = selection
		if resolved.Path != "" {
			result.Path = resolved.Path
			return logCodexSearch(log, operationID, result)
		}
	}
	if candidate, source := recordedCodexCandidate(); candidate != "" {
		selection := providerconfig.CodexInstallationForPath(candidate)
		resolved := resolveCodexInstallation(selection, log, operationID)
		result.Candidates++
		result.Completed = resolved.Completed
		result.Installation = selection
		log.Debug("codex recorded installation observed", "module", "providerhost", "operation_id", operationID,
			"candidate", candidate, "source", source, "resolved", resolved.Path)
		if resolved.Path != "" {
			result.Path = resolved.Path
			return logCodexSearch(log, operationID, result)
		}
	}
	if len(directories) == 0 {
		log.Debug("codex location search unavailable", "module", "providerhost",
			"operation_id", operationID, "cause_type", string(seam.CredentialCauseObservationUnavailable))
		return result
	}
	result.Completed = true
	names := codexExecutableNames()
	for _, directory := range directories {
		for _, name := range names {
			candidate := filepath.Join(directory, name)
			if _, err := os.Lstat(candidate); err != nil {
				continue
			}
			result.Candidates++
			selection := providerconfig.CodexInstallationForPath(candidate)
			candidateResult := resolveCodexInstallation(selection, log, operationID)
			resolved := candidateResult.Path
			log.Debug("codex location candidate", "module", "providerhost", "operation_id", operationID,
				"candidate", candidate, "resolved", resolved, "pinnable", resolved != "")
			if resolved != "" && result.Path == "" {
				result.Path = resolved
				result.Installation = selection
			}
			if result.Candidates >= codexSearchCandidateLimit {
				log.Debug("codex location candidate limit reached", "module", "providerhost",
					"operation_id", operationID, "candidates", result.Candidates)
				return logCodexSearch(log, operationID, result)
			}
		}
	}
	return logCodexSearch(log, operationID, result)
}

// logCodexSearch records the one line a later question about this search needs:
// how far it looked, how many candidates existed, and the exact path it chose.
func logCodexSearch(log *slog.Logger, operationID string, result codexSearch) codexSearch {
	log.Debug("codex location search observed", "module", "providerhost", "operation_id", operationID,
		"directories", result.Directories, "candidates", result.Candidates,
		"resolved", result.Path, "completed", result.Completed,
		"app_bundle_checked", result.AppBundleChecked,
		"provenance", string(seam.ProvenanceKnownLocation))
	return result
}

// ResolveCodexExecutablePath is the seam the native file picker's host handler
// uses: it turns one absolute path an operator pointed at into the exact path
// enrollment would pin, so Details shows the pinned value and not a wrapper.
// It resolves and validates; it enrolls nothing and launches nothing.
func ResolveCodexExecutablePath(path string) (string, bool) {
	resolved, _, ok := ResolveCodexInstallationPath(path)
	return resolved, ok
}

// ResolveCodexInstallationPath returns both the current executable and the
// original host-observed locator, preserving wrappers and .app bundles through
// enrollment. The latter is safe to persist only after resolver validation.
func ResolveCodexInstallationPath(path string) (string, string, bool) {
	selection := providerconfig.CodexInstallationForPath(path)
	resolved := resolveCodexInstallation(selection, slog.Default(), "native-file-pick")
	if resolved.Path == "" {
		return "", "", false
	}
	return resolved.Path, resolved.Installation.Path, true
}

func codexAppBundleExecutable(path string) (string, bool) {
	if !strings.EqualFold(filepath.Ext(filepath.Clean(path)), ".app") {
		return "", false
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", false
	}
	executable := filepath.Join(path, "Contents", "Resources", "codex")
	if !regularFile(executable) {
		return "", false
	}
	return executable, true
}

// pinnableCodexPath is the single definition of "this path may be pinned": an
// absolute, syntactically valid, existing regular non-symlink file, with any
// wrapper resolved to the executable behind it.
func pinnableCodexPath(path string) (string, bool) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" || !filepath.IsAbs(trimmed) {
		return "", false
	}
	clean := filepath.Clean(trimmed)
	if !validExecutable(clean) {
		return "", false
	}
	resolved, _ := resolveCodexCandidate(clean)
	if resolved == "" || !validExecutable(resolved) || !regularFile(resolved) {
		return "", false
	}
	return resolved, true
}

// regularFile is presence only: an existing regular file that is not a symlink.
// Lstat is deliberate, so a symlink never satisfies this check.
func regularFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// finalCodexTarget accepts one target a wrapper named and returns the path to
// pin for it. A wrapper never chains to another wrapper: an unrecognized
// extension is refused rather than followed.
func finalCodexTarget(target string) (string, bool) {
	if target == "" || !filepath.IsAbs(target) {
		return "", false
	}
	clean := filepath.Clean(target)
	if !validExecutable(clean) || !regularFile(clean) {
		return "", false
	}
	switch strings.ToLower(filepath.Ext(clean)) {
	case ".exe", "":
		return clean, true
	case ".js", ".cjs", ".mjs":
		return preferNativeSibling(clean), true
	}
	return "", false
}

// appendSearchDirectory keeps the per-OS lists short to write and exact to read:
// it drops empties, relative entries and duplicates, and enforces the bound.
func appendSearchDirectory(out []string, seen map[string]struct{}, candidate string) []string {
	trimmed := strings.TrimSpace(candidate)
	if trimmed == "" || len(out) >= codexSearchDirectoryLimit {
		return out
	}
	trimmed = strings.Trim(trimmed, `"`)
	if !filepath.IsAbs(trimmed) {
		return out
	}
	clean := filepath.Clean(trimmed)
	key := searchDirectoryKey(clean)
	if _, duplicate := seen[key]; duplicate {
		return out
	}
	seen[key] = struct{}{}
	return append(out, clean)
}

// appendChildDirectories adds the immediate subdirectories of one known
// location, for installers that nest the executable under a content-addressed
// directory. Bounded by codexSiblingEntryLimit; a directory that cannot be
// listed contributes nothing (the parent itself was already added).
func appendChildDirectories(out []string, seen map[string]struct{}, parent string) []string {
	if strings.TrimSpace(parent) == "" {
		return out
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		return out
	}
	for i, entry := range entries {
		if i >= codexSiblingEntryLimit {
			break
		}
		if entry.IsDir() {
			out = appendSearchDirectory(out, seen, filepath.Join(parent, entry.Name()))
		}
	}
	return out
}

// pathListDirectories is the PATH entries of this process, in PATH order.
func pathListDirectories(out []string, seen map[string]struct{}) []string {
	for _, entry := range filepath.SplitList(os.Getenv("PATH")) {
		out = appendSearchDirectory(out, seen, entry)
	}
	return out
}
