package tools

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// Path classes a read boundary verdict reports in logs.
const (
	ReadPathProject      = "project_folder"
	ReadPathAddedFolder  = "added_folder"
	ReadPathOutside      = "outside"
	ReadPathLinkOutside  = "link_outside"
	ReadPathUnresolvable = "unresolvable"
	// Credential classes: refused at the Project tier even inside the project
	// folder or a folder the operator added.
	ReadPathSSHKeys          = "ssh_keys"
	ReadPathCredentialStore  = "os_credential_store"
	ReadPathCloudCredentials = "cloud_credentials"
	ReadPathBrowserProfile   = "browser_profile"
	ReadPathGormlinData      = "gormlin_data"
	ReadPathGitMetadata      = "git_metadata"
)

// Rules a read boundary verdict names in logs; an operator rule is named by
// its rule key instead.
const (
	ReadRuleProjectFolder = "project_folder"
	ReadRuleBoundary      = "project_read_boundary"
	ReadRuleCredential    = "project_read_credential_location"
)

// readRefusalPrefix starts every read boundary refusal reason, so the tier's
// refusal sentence can give the operator the matching advice.
const readRefusalPrefix = "project mode reads "

// ReadBoundary is where the Project tier lets the agent read: the conversation
// workspace plus folders the operator added with a permission rule, minus
// credential locations. Every path is resolved first (symlinks, Windows
// junctions, ".."), and containment is decided by file identity, not by
// spelling, so neither a link nor a case-insensitive volume leads out.
type ReadBoundary struct {
	folders     []boundaryFolder
	credentials []credentialRoot
	base        string
	// enrolledErr is why the enrolled credential files could not be listed;
	// every read is then refused, because none can be shown not to be one.
	enrolledErr error

	mu    sync.Mutex
	stats map[string]os.FileInfo // per call: ancestors looked at, nil when missing
	links linkIndex              // per call: credential files with several names

	decided   []*decidedPlace    // what the call's permission decision was made about
	again     []func() bool      // each repeats a permission decision of the call
	answered  []toolperm.Verdict // Asks the operator allowed in this call
	operation string             // for the logs
}

type boundaryFolder struct {
	path, class, rule string
	info              os.FileInfo
}

type credentialRoot struct {
	path, folded, class string
	info                os.FileInfo // nil when it does not exist
}

// CredentialSources names the credential locations whose place is configured
// rather than fixed. Each owner reports its own active and default places.
type CredentialSources struct {
	DataRoot              string
	CodexHome             string
	ClaudeCredentialsPath string
	// EnrolledFiles lists the file locators of every enabled credential
	// source the credential authority holds, the saved places its observers
	// read sign-ins from, without reading what is in them. nil: none.
	EnrolledFiles func() ([]string, error)
}

// ReadVerdict is one read boundary decision. Reason is plain words for the
// operator and the model; PathClass, Rule and Cause go to the logs.
type ReadVerdict struct {
	Allowed   bool
	Path      string
	PathClass string
	Rule      string
	Cause     string
	Reason    string

	// checked is the file or folder the path led to when it was checked, and
	// missing why there was none. What is opened on the verdict must be it.
	checked os.FileInfo
	missing error
	// decided: Path is where the call's permission decision was made about, so
	// what is opened must also still be there.
	decided bool
}

// NewReadBoundary builds the boundary for one call. Relative paths are taken
// against the first workspace root, as the fs tools take them.
func NewReadBoundary(workspaceRoots []string, added []toolperm.AddedFolder, sources CredentialSources) *ReadBoundary {
	b := &ReadBoundary{stats: map[string]os.FileInfo{}}
	if len(workspaceRoots) > 0 {
		b.base = workspaceRoots[0]
	}
	addFolder := func(path, class, rule string) {
		folder, ok := openBoundaryFolder(path, class, rule)
		if ok {
			b.folders = append(b.folders, folder)
		}
	}
	for _, root := range workspaceRoots {
		addFolder(root, ReadPathProject, ReadRuleProjectFolder)
	}
	for _, folder := range added {
		if !filepath.IsAbs(folder.Path) {
			continue // a rule scope is an absolute path; a relative one names no folder
		}
		addFolder(folder.Path, ReadPathAddedFolder, folder.RuleKey)
	}
	roots, enrolledErr := credentialLocations(sources)
	b.enrolledErr = enrolledErr
	for _, root := range roots {
		spellings := []string{}
		if clean, err := filepath.Abs(filepath.Clean(root.path)); err == nil {
			spellings = append(spellings, clean)
		}
		resolved, err := localFS.resolve(root.path)
		if err == nil {
			spellings = append(spellings, resolved)
		}
		// Both spellings are kept: a credential folder that is itself a link
		// is refused by either name.
		for _, spelling := range spellings {
			b.credentials = append(b.credentials, credentialRoot{path: spelling, folded: strings.ToLower(spelling), class: root.class})
		}
		if err == nil {
			if info, statErr := localFS.stat(resolved); statErr == nil {
				b.credentials = append(b.credentials, credentialRoot{path: resolved, folded: strings.ToLower(resolved), class: root.class, info: info})
			}
		}
	}
	return b
}

// Check decides one read of raw. The path is resolved first (symlinks,
// junctions, ".."); containment and the credential list are both checked on
// the resolved path.
func (b *ReadBoundary) Check(raw string) ReadVerdict {
	lexical, err := b.lexicalPath(raw)
	if err != nil {
		return ReadVerdict{PathClass: ReadPathUnresolvable, Rule: ReadRuleBoundary, Cause: err.Error(),
			Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and " + quoted(raw) + " could not be resolved to a folder"}
	}
	if b.untouchable(lexical) {
		// A device path or a network share outside every folder is refused
		// without being opened: opening a share can send the user's sign-in.
		return ReadVerdict{Path: lexical, PathClass: ReadPathOutside, Rule: ReadRuleBoundary,
			Cause:  "a device path or a network share outside every allowed folder is not opened",
			Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and " + quoted(raw) + " is outside them"}
	}
	if class, ok := b.credentialBySpelling(lexical); ok {
		return credentialVerdict(lexical, class)
	}
	resolved, err := localFS.resolve(lexical)
	if errors.Is(err, pathid.ErrNetworkPath) {
		return networkLinkVerdict(raw, lexical, err)
	}
	if err != nil {
		return unfollowedVerdict(raw, err)
	}
	checked, missing := b.identify(resolved)
	verdict := b.decide(raw, lexical, resolved, true)
	verdict.checked, verdict.missing = checked, missing
	return verdict
}

// decide classifies a resolved path. Credential locations are matched by
// spelling (ignoring case) and by file identity of every ancestor; folders by
// file identity.
func (b *ReadBoundary) decide(raw, lexical, resolved string, cached bool) ReadVerdict {
	if b.enrolledErr != nil {
		return ReadVerdict{Path: resolved, PathClass: ReadPathUnresolvable, Rule: ReadRuleCredential,
			Cause: "the enrolled credential files could not be listed: " + b.enrolledErr.Error(),
			Reason: readRefusalPrefix + "nothing while the list of saved sign-in files cannot be read, so " + quoted(raw) +
				" cannot be shown not to be one of them"}
	}
	for _, path := range []string{resolved, lexical} {
		if class, ok := b.credentialBySpelling(path); ok {
			return credentialVerdict(resolved, class)
		}
	}
	folder := -1
	for current := resolved; ; current = filepath.Dir(current) {
		if info := b.stat(current, cached); info != nil {
			for _, root := range b.credentials {
				if root.info != nil && os.SameFile(info, root.info) {
					return credentialVerdict(resolved, root.class)
				}
			}
			if folder < 0 {
				for i, candidate := range b.folders {
					if os.SameFile(info, candidate.info) {
						folder = i
						break
					}
				}
			}
		}
		if filepath.Dir(current) == current {
			break
		}
	}
	if folder >= 0 {
		found := b.folders[folder]
		if gitMetadataBySpelling(resolved) || gitMetadataBySpelling(lexical) {
			return ReadVerdict{Allowed: true, Path: resolved, PathClass: ReadPathGitMetadata, Rule: found.rule,
				Cause: "the resolved path is Git metadata inside " + found.class}
		}
		return ReadVerdict{Allowed: true, Path: resolved, PathClass: found.class, Rule: found.rule,
			Cause: "the resolved path is inside " + found.class}
	}
	for _, candidate := range b.folders {
		if pathid.Within(lexical, candidate.path) || pathid.CoversWith(candidate.path, lexical, localFS.stat) {
			return ReadVerdict{Path: resolved, PathClass: ReadPathLinkOutside, Rule: ReadRuleBoundary,
				Cause:  "a link inside " + candidate.class + " resolves outside every allowed folder",
				Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and " + quoted(raw) + " is a link that leads outside them"}
		}
	}
	return ReadVerdict{Path: resolved, PathClass: ReadPathOutside, Rule: ReadRuleBoundary,
		Cause:  "the resolved path is outside the project folder and every added folder",
		Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and " + quoted(raw) + " is outside them"}
}

func networkLinkVerdict(raw, path string, err error) ReadVerdict {
	return ReadVerdict{Path: path, PathClass: ReadPathLinkOutside, Rule: ReadRuleBoundary, Cause: err.Error(),
		Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and " + quoted(raw) + " is a link that leads to a network location, which is not opened"}
}

func unfollowedVerdict(raw string, err error) ReadVerdict {
	return ReadVerdict{PathClass: ReadPathUnresolvable, Rule: ReadRuleBoundary, Cause: err.Error(),
		Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and a link in " + quoted(raw) + " could not be followed to check where it leads"}
}

func credentialVerdict(resolved, class string) ReadVerdict {
	return ReadVerdict{Path: resolved, PathClass: class, Rule: ReadRuleCredential,
		Cause:  "the resolved path is inside a credential location (" + class + ")",
		Reason: readRefusalPrefix + "no credential locations, and " + quoted(resolved) + " is inside one (" + credentialClassWords(class) + ")"}
}
