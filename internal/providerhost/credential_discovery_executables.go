package providerhost

// The prerequisite-executable rows of the 2026-09-22 additive amendment to
// contracts/catalog/credential-discovery.v1.md: node, npm, and the Claude Code
// CLI. They exist because the project lead's 12:49 ruling makes the Claude subscription route
// the Claude Code sign-in file: not signed in means the app offers to install the
// CLI through npm and then launch its sign-in, and it can only offer what it has
// actually observed on this machine.
//
// This is a machine-fact read, exactly like codex_locate.go: it walks the host's
// own fixed per-OS list, PATH included, and reports one resolved absolute path.
// It launches nothing, reads no file's contents, and reports presence only. A
// found row is "this program is on this machine", never a credential.
//
// Unlike the Codex row it does NOT resolve a wrapper to the script behind it: for
// node, npm, and claude the launchable entry (npm.cmd, claude.cmd) IS what the
// host would run, so the path reported is the path a later command would invoke.

import (
	"log/slog"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// executableCandidate is one prerequisite program: its stable row identity, the
// consumer-facing label, and the file names this host recognizes for it.
type executableCandidate struct {
	SourceID string
	Kind     seam.CredentialSourceKind
	Label    string
	Names    []string
}

// executableSearch is the outcome of one program's search. Completed false means
// the search could not be performed at all, which is not-checked with
// observation-unavailable — never an assumed absent. Completed true with an empty
// Path is a completed search that resolved nothing, which is absent.
type executableSearch struct {
	Path        string
	Candidates  int
	Directories int
	Completed   bool
}

// prerequisiteExecutables is the fixed row order. Node comes before npm and npm
// before claude because that is the order the install lane depends on them, so a
// surface reading the rows top to bottom reads the chain in order.
func prerequisiteExecutables() []executableCandidate {
	return []executableCandidate{
		{SourceID: "native:anthropic:node", Kind: seam.CredentialSourceKindNodeExecutable,
			Label: "Node.js", Names: nodeExecutableNames()},
		{SourceID: "native:anthropic:npm", Kind: seam.CredentialSourceKindNpmExecutable,
			Label: "npm", Names: npmExecutableNames()},
		{SourceID: "native:anthropic:claude-cli", Kind: seam.CredentialSourceKindClaudeExecutable,
			Label: "Claude Code CLI", Names: claudeExecutableNames()},
	}
}

// executableRows reports the three prerequisite rows, in fixed order. Every row
// carries the same provider as the Claude sign-in row it serves: these programs
// are in the table for the Claude subscription route and for nothing else.
func (d *CredentialDiscoverer) executableRows(operationID string) []seam.DiscoveredCredentialSource {
	directories := nodeToolSearchDirectories()
	rows := make([]seam.DiscoveredCredentialSource, 0, 3)
	for _, candidate := range prerequisiteExecutables() {
		row := seam.DiscoveredCredentialSource{SourceID: candidate.SourceID,
			Provider: seam.CredentialSourceProviderAnthropic, Kind: candidate.Kind,
			Label: candidate.Label, State: seam.CredentialSourceNotChecked,
			CauseType: seam.CredentialCauseObservationUnavailable}
		search := locateExecutable(d.log, operationID, candidate, directories)
		switch {
		case search.Path != "":
			row.State, row.CauseType = seam.CredentialSourceFound, ""
			row.Endpoint, row.Provenance = search.Path, seam.ProvenanceKnownLocation
		case search.Completed:
			row.State, row.CauseType = seam.CredentialSourceAbsent, ""
		}
		rows = append(rows, row)
	}
	return rows
}

// locateExecutable walks directories for candidate's recognized names and returns
// the first launchable absolute path it found, plus the counts a later question
// about this search needs. It logs the search, never a directory listing.
func locateExecutable(log *slog.Logger, operationID string, candidate executableCandidate, directories []string) executableSearch {
	if log == nil {
		log = slog.Default()
	}
	result := executableSearch{Directories: len(directories)}
	if len(directories) == 0 || len(candidate.Names) == 0 {
		log.Debug("prerequisite executable search unavailable", "module", string(seam.ModuleProviderHost),
			"operation_id", operationID, "source_id", candidate.SourceID,
			"cause_type", string(seam.CredentialCauseObservationUnavailable))
		return result
	}
	result.Completed = true
	for _, directory := range directories {
		for _, name := range candidate.Names {
			path := filepath.Join(directory, name)
			if !launchableExecutable(path) {
				continue
			}
			result.Candidates++
			if result.Path == "" && validExecutable(path) {
				result.Path = filepath.Clean(path)
			}
			if result.Candidates >= codexSearchCandidateLimit {
				return logExecutableSearch(log, operationID, candidate, result)
			}
		}
	}
	return logExecutableSearch(log, operationID, candidate, result)
}

// logExecutableSearch records how far the search looked, how many candidates
// existed, and the exact path it chose, so nobody reads this source to find out.
func logExecutableSearch(log *slog.Logger, operationID string, candidate executableCandidate, result executableSearch) executableSearch {
	log.Debug("prerequisite executable search observed", "module", string(seam.ModuleProviderHost),
		"operation_id", operationID, "source_id", candidate.SourceID,
		"directories", result.Directories, "candidates", result.Candidates,
		"resolved", result.Path, "completed", result.Completed,
		"provenance", string(seam.ProvenanceKnownLocation))
	return result
}

// ResolvePrerequisiteExecutable is the seam the Claude Code setup host uses: it
// answers the one question "where is npm / where is claude on this machine?" with
// the same fixed search and the same rules discovery publishes, so a consent
// screen, a receipt, and a discovery row can never name different programs.
// kind must be one of the three prerequisite kinds; anything else reports false.
func ResolvePrerequisiteExecutable(log *slog.Logger, kind seam.CredentialSourceKind) (string, bool) {
	directories := nodeToolSearchDirectories()
	for _, candidate := range prerequisiteExecutables() {
		if candidate.Kind != kind {
			continue
		}
		search := locateExecutable(log, "", candidate, directories)
		return search.Path, search.Path != ""
	}
	return "", false
}
