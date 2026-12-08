package tools

import (
	"context"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/appdata"
	credanthropic "github.com/jeffpierce/gormlin/internal/credential/anthropic"
	credcodex "github.com/jeffpierce/gormlin/internal/credential/codex"
	"github.com/jeffpierce/gormlin/internal/ms365mcp"
	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/seam"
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

	mu    sync.Mutex
	stats map[string]os.FileInfo // per call: ancestors looked at, nil when missing
}

type boundaryFolder struct {
	path, class, rule string
	info              os.FileInfo // nil when the folder does not exist yet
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
}

// NewReadBoundary builds the boundary for one call. Relative paths are taken
// against the first workspace root, as the fs tools take them.
func NewReadBoundary(workspaceRoots []string, added []toolperm.AddedFolder, sources CredentialSources) *ReadBoundary {
	b := &ReadBoundary{stats: map[string]os.FileInfo{}}
	if len(workspaceRoots) > 0 {
		b.base = workspaceRoots[0]
	}
	addFolder := func(path, class, rule string) {
		resolved, err := pathid.ResolveLenient(path)
		if err != nil {
			return
		}
		folder := boundaryFolder{path: resolved, class: class, rule: rule}
		if info, statErr := os.Stat(resolved); statErr == nil {
			folder.info = info
		}
		b.folders = append(b.folders, folder)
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
	for _, root := range credentialLocations(sources) {
		spellings := []string{}
		if clean, err := filepath.Abs(filepath.Clean(root.path)); err == nil {
			spellings = append(spellings, clean)
		}
		resolved, err := pathid.ResolveLenient(root.path)
		if err == nil {
			spellings = append(spellings, resolved)
		}
		// Both spellings are kept: a credential folder that is itself a link
		// is refused by either name.
		for _, spelling := range spellings {
			b.credentials = append(b.credentials, credentialRoot{path: spelling, folded: strings.ToLower(spelling), class: root.class})
		}
		if err == nil {
			if info, statErr := os.Stat(resolved); statErr == nil {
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
	resolved, err := pathid.Resolve(lexical)
	if err != nil {
		return ReadVerdict{PathClass: ReadPathUnresolvable, Rule: ReadRuleBoundary, Cause: err.Error(),
			Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and a link in " + quoted(raw) + " could not be followed to check where it leads"}
	}
	return b.decide(raw, lexical, resolved, true)
}

// decide classifies a resolved path. Credential locations are matched by
// spelling (ignoring case) and by file identity of every ancestor; folders by
// file identity, or by spelling for a folder that does not exist yet.
func (b *ReadBoundary) decide(raw, lexical, resolved string, cached bool) ReadVerdict {
	for _, path := range []string{resolved, lexical} {
		if class, ok := b.credentialBySpelling(path); ok {
			return credentialVerdict(raw, resolved, class)
		}
	}
	folder := -1
	for current := resolved; ; current = filepath.Dir(current) {
		if info := b.stat(current, cached); info != nil {
			for _, root := range b.credentials {
				if root.info != nil && os.SameFile(info, root.info) {
					return credentialVerdict(raw, resolved, root.class)
				}
			}
			if folder < 0 {
				for i, candidate := range b.folders {
					if candidate.info != nil && os.SameFile(info, candidate.info) {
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
	if folder < 0 {
		for i, candidate := range b.folders {
			if candidate.info == nil && pathid.Within(resolved, candidate.path) {
				folder = i
				break
			}
		}
	}
	if folder >= 0 {
		found := b.folders[folder]
		return ReadVerdict{Allowed: true, Path: resolved, PathClass: found.class, Rule: found.rule,
			Cause: "the resolved path is inside " + found.class}
	}
	for _, candidate := range b.folders {
		if pathid.Within(lexical, candidate.path) || pathid.Covers(candidate.path, lexical) {
			return ReadVerdict{Path: resolved, PathClass: ReadPathLinkOutside, Rule: ReadRuleBoundary,
				Cause:  "a link inside " + candidate.class + " resolves outside every allowed folder",
				Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and " + quoted(raw) + " is a link that leads outside them"}
		}
	}
	return ReadVerdict{Path: resolved, PathClass: ReadPathOutside, Rule: ReadRuleBoundary,
		Cause:  "the resolved path is outside the project folder and every added folder",
		Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and " + quoted(raw) + " is outside them"}
}

func credentialVerdict(raw, resolved, class string) ReadVerdict {
	return ReadVerdict{Path: resolved, PathClass: class, Rule: ReadRuleCredential,
		Cause:  "the resolved path is inside a credential location (" + class + ")",
		Reason: readRefusalPrefix + "no credential locations, and " + quoted(raw) + " is inside one (" + credentialClassWords(class) + ")"}
}

// CheckEntry decides one entry a list or search walk meets, before the walk
// descends into it or reads it. parent is the verdict of the folder holding
// it. A plain file or folder inside an allowed folder is inside it too, so
// only the credential list is checked; a link, a junction or any other
// reparse point is resolved and checked in full.
func (b *ReadBoundary) CheckEntry(parent ReadVerdict, path string, entry fs.DirEntry) ReadVerdict {
	if !parent.Allowed || entry == nil || entry.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return b.Check(path)
	}
	info, err := entry.Info()
	if err != nil || pathid.IsReparsePoint(info) {
		return b.Check(path)
	}
	resolved := filepath.Join(parent.Path, entry.Name())
	for _, spelling := range []string{resolved, path} {
		if class, ok := b.credentialBySpelling(spelling); ok {
			return credentialVerdict(path, resolved, class)
		}
	}
	for _, root := range b.credentials {
		if root.info != nil && os.SameFile(info, root.info) {
			return credentialVerdict(path, resolved, root.class)
		}
	}
	return ReadVerdict{Allowed: true, Path: resolved, PathClass: parent.PathClass, Rule: parent.Rule, Cause: parent.Cause}
}

// Open checks raw and opens what the verdict allowed, then confirms the open
// handle is where the check looked: the operating system's own path for the
// handle must be allowed too. A refusal comes back as a verdict with a nil
// file and nil error; err is an open failure on an allowed path.
func (b *ReadBoundary) Open(raw string) (*os.File, ReadVerdict, error) {
	verdict := b.Check(raw)
	if !verdict.Allowed {
		return nil, verdict, nil
	}
	return b.OpenVerdict(verdict, raw)
}

// OpenVerdict opens an allowed verdict's path and confirms the handle, as Open.
func (b *ReadBoundary) OpenVerdict(verdict ReadVerdict, raw string) (*os.File, ReadVerdict, error) {
	file, err := os.Open(verdict.Path)
	if err != nil {
		return nil, verdict, err
	}
	if opened, ok := b.confirmOpen(file, raw, verdict); !ok {
		_ = file.Close()
		return nil, opened, nil
	}
	return file, verdict, nil
}

func (b *ReadBoundary) confirmOpen(file *os.File, raw string, verdict ReadVerdict) (ReadVerdict, bool) {
	final, err := pathid.FinalPath(file)
	if err == nil {
		opened := b.decide(raw, final, final, false)
		if opened.Allowed {
			return verdict, true
		}
		if opened.Rule == ReadRuleCredential {
			opened.Cause = "the file opened is inside a credential location (" + opened.PathClass + "): the path changed between the check and the open"
			return opened, false
		}
		return changedVerdict(raw, final, "the file opened is outside every allowed folder: the path changed between the check and the open"), false
	}
	// No handle path on this platform: the handle must be the file now at the
	// checked path, and that path must still resolve to itself.
	handleInfo, handleErr := file.Stat()
	pathInfo, pathErr := os.Stat(verdict.Path)
	again, againErr := pathid.Resolve(verdict.Path)
	if handleErr == nil && pathErr == nil && againErr == nil && again == verdict.Path && os.SameFile(handleInfo, pathInfo) {
		return verdict, true
	}
	return changedVerdict(raw, verdict.Path, "the file opened is not the file checked: the path changed between the check and the open"), false
}

func changedVerdict(raw, path, cause string) ReadVerdict {
	return ReadVerdict{Path: path, PathClass: ReadPathLinkOutside, Rule: ReadRuleBoundary, Cause: cause,
		Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and " + quoted(raw) + " changed while it was being opened and now leads outside them"}
}

func (b *ReadBoundary) stat(path string, cached bool) os.FileInfo {
	if !cached {
		info, err := os.Stat(path)
		if err != nil {
			return nil
		}
		return info
	}
	b.mu.Lock()
	info, ok := b.stats[path]
	b.mu.Unlock()
	if ok {
		return info
	}
	info, err := os.Stat(path)
	if err != nil {
		info = nil
	}
	b.mu.Lock()
	if b.stats == nil {
		b.stats = map[string]os.FileInfo{}
	}
	b.stats[path] = info
	b.mu.Unlock()
	return info
}

// untouchable is a Windows device path (\\.\ or \\?\) or a network share
// outside every folder: it is refused without being resolved.
func (b *ReadBoundary) untouchable(lexical string) bool {
	if runtime.GOOS != "windows" || !strings.HasPrefix(lexical, `\\`) {
		return false
	}
	if strings.HasPrefix(lexical, `\\.\`) || strings.HasPrefix(lexical, `\\?\`) {
		return true
	}
	folded := strings.ToLower(lexical)
	for _, folder := range b.folders {
		if pathid.Within(folded, strings.ToLower(folder.path)) {
			return false
		}
	}
	return true
}

func (b *ReadBoundary) lexicalPath(raw string) (string, error) {
	if raw == "" {
		raw = b.base
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		raw = filepath.Join(home, strings.TrimLeft(strings.TrimPrefix(raw, "~"), `/\`))
	}
	if !filepath.IsAbs(raw) {
		if b.base == "" {
			return "", errors.New("a relative path needs a workspace root and this call has none")
		}
		raw = filepath.Join(b.base, raw)
	}
	return filepath.Abs(filepath.Clean(raw))
}

// credentialBySpelling compares without regard to case: macOS and Windows
// file systems usually ignore case, and ~/.SSH must not slip past ~/.ssh.
func (b *ReadBoundary) credentialBySpelling(path string) (string, bool) {
	folded := strings.ToLower(filepath.Clean(path))
	for _, root := range b.credentials {
		if pathid.Within(folded, root.folded) {
			return root.class, true
		}
	}
	return "", false
}

func quoted(raw string) string {
	if raw == "" {
		return "the workspace root"
	}
	return `"` + boundedTarget(raw) + `"`
}

func credentialClassWords(class string) string {
	switch class {
	case ReadPathSSHKeys:
		return "SSH keys"
	case ReadPathCredentialStore:
		return "an OS keychain or credential store"
	case ReadPathCloudCredentials:
		return "saved tool or cloud credentials"
	case ReadPathBrowserProfile:
		return "a browser profile"
	case ReadPathGormlinData:
		return "Gormlin's own data"
	}
	return class
}

// credentialLocations is the fixed list of places the Project tier never
// reads. Every platform's entries are listed on every platform: a path that
// does not exist cannot be read either way, and one list is easier to audit.
func credentialLocations(sources CredentialSources) []credentialRoot {
	dataRoot := sources.DataRoot
	home, _ := os.UserHomeDir()
	var out []credentialRoot
	add := func(class string, paths ...string) {
		for _, path := range paths {
			if path != "" {
				out = append(out, credentialRoot{path: path, class: class})
			}
		}
	}
	inHome := func(parts ...string) string {
		if home == "" {
			return ""
		}
		return filepath.Join(append([]string{home}, parts...)...)
	}
	add(ReadPathSSHKeys, inHome(".ssh"))
	add(ReadPathCredentialStore,
		inHome("Library", "Keychains"), inHome(".local", "share", "keyrings"), inHome(".local", "share", "kwalletd"),
		inHome(".gnome2", "keyrings"), inHome(".config", "gnome-keyring"), inHome(".gnupg"), inHome(".password-store"),
		inHome("AppData", "Roaming", "Microsoft", "Credentials"), inHome("AppData", "Roaming", "Microsoft", "Vault"),
		inHome("AppData", "Roaming", "Microsoft", "Protect"), inHome("AppData", "Local", "Microsoft", "Credentials"),
		inHome("AppData", "Local", "Microsoft", "Vault"))
	if runtime.GOOS == "darwin" {
		add(ReadPathCredentialStore, "/Library/Keychains")
	}
	for _, variable := range []string{"APPDATA", "LOCALAPPDATA"} {
		if base := os.Getenv(variable); base != "" {
			add(ReadPathCredentialStore, filepath.Join(base, "Microsoft", "Credentials"),
				filepath.Join(base, "Microsoft", "Vault"), filepath.Join(base, "Microsoft", "Protect"))
		}
	}
	add(ReadPathCloudCredentials,
		inHome(".aws"), inHome(".azure"), inHome(".config", "gcloud"), inHome("AppData", "Roaming", "gcloud"),
		inHome(".kube"), inHome(".docker"), inHome(".config", "gh"), inHome(".netrc"), inHome("_netrc"), inHome(".git-credentials"))
	if roaming := os.Getenv("APPDATA"); roaming != "" {
		add(ReadPathCloudCredentials, filepath.Join(roaming, "gcloud")) // Windows Google ADC and gcloud config
	}
	// A tool's own environment variable moves its credentials; the moved
	// place is active and the default above stays refused too.
	add(ReadPathCloudCredentials, envPaths("AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "AZURE_CONFIG_DIR",
		"CLOUDSDK_CONFIG", "GOOGLE_APPLICATION_CREDENTIALS", "KUBECONFIG", "DOCKER_CONFIG", "GH_CONFIG_DIR", "NETRC")...)
	add(ReadPathCredentialStore, envPaths("GNUPGHOME", "PASSWORD_STORE_DIR")...)
	// Model sign-ins Gormlin itself uses: each owner reports its active and
	// default places, so this list follows the code that reads them.
	add(ReadPathCloudCredentials, credcodex.CredentialLocations(sources.CodexHome)...)
	add(ReadPathCloudCredentials, credanthropic.CredentialLocations(sources.ClaudeCredentialsPath)...)
	add(ReadPathBrowserProfile,
		inHome(".config", "google-chrome"), inHome(".config", "chromium"), inHome(".config", "microsoft-edge"),
		inHome(".config", "BraveSoftware"), inHome(".config", "vivaldi"), inHome(".config", "opera"), inHome(".mozilla"),
		inHome("snap", "firefox"), inHome("snap", "chromium"),
		inHome("Library", "Application Support", "Google", "Chrome"), inHome("Library", "Application Support", "Chromium"),
		inHome("Library", "Application Support", "Microsoft Edge"), inHome("Library", "Application Support", "BraveSoftware"),
		inHome("Library", "Application Support", "Vivaldi"), inHome("Library", "Application Support", "Firefox"),
		inHome("Library", "Application Support", "com.operasoftware.Opera"), inHome("Library", "Application Support", "Arc"),
		inHome("Library", "Safari"), inHome("Library", "Cookies"), inHome("Library", "Containers", "com.apple.Safari"),
		inHome("AppData", "Local", "Google", "Chrome", "User Data"), inHome("AppData", "Local", "Chromium", "User Data"),
		inHome("AppData", "Local", "Microsoft", "Edge", "User Data"), inHome("AppData", "Local", "BraveSoftware", "Brave-Browser", "User Data"),
		inHome("AppData", "Local", "Vivaldi", "User Data"), inHome("AppData", "Roaming", "Mozilla", "Firefox"),
		inHome("AppData", "Roaming", "Opera Software"))
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		add(ReadPathBrowserProfile, filepath.Join(local, "Google", "Chrome", "User Data"), filepath.Join(local, "Chromium", "User Data"),
			filepath.Join(local, "Microsoft", "Edge", "User Data"), filepath.Join(local, "BraveSoftware", "Brave-Browser", "User Data"),
			filepath.Join(local, "Vivaldi", "User Data"))
	}
	if roaming := os.Getenv("APPDATA"); roaming != "" {
		add(ReadPathBrowserProfile, filepath.Join(roaming, "Mozilla", "Firefox"), filepath.Join(roaming, "Opera Software"))
	}
	// Gormlin's own data root holds its settings, transcripts, browser profile
	// and protected secrets; both the configured root and the default are kept.
	add(ReadPathGormlinData, dataRoot, inHome(".gormlin"))
	if root, err := appdata.DefaultRoot(); err == nil {
		add(ReadPathGormlinData, root)
	}
	// The Microsoft 365 sign-in lives beside the data root, not inside it.
	add(ReadPathGormlinData, ms365mcp.CredentialLocations(dataRoot)...)
	return out
}

// envPaths is every path the named environment variables hold; KUBECONFIG
// may hold a list.
func envPaths(names ...string) []string {
	var out []string
	for _, name := range names {
		for _, path := range filepath.SplitList(os.Getenv(name)) {
			if strings.TrimSpace(path) != "" && filepath.IsAbs(path) {
				out = append(out, path)
			}
		}
	}
	return out
}

// FileURLPath returns the local path a file: URL (or view-source:file:) names.
func FileURLPath(raw string) (string, bool) {
	value := strings.TrimSpace(raw)
	if len(value) >= len("view-source:") && strings.EqualFold(value[:len("view-source:")], "view-source:") {
		value = strings.TrimSpace(value[len("view-source:"):])
	}
	parsed, err := url.Parse(value)
	if err != nil || !strings.EqualFold(parsed.Scheme, "file") {
		return "", false
	}
	path := parsed.Path
	if parsed.Host != "" && !strings.EqualFold(parsed.Host, "localhost") {
		// file://server/share/x is a network share.
		return `\\` + parsed.Host + filepath.FromSlash(path), true
	}
	if len(path) >= 3 && path[0] == '/' && path[2] == ':' {
		path = path[1:] // file:///C:/x
	}
	return filepath.FromSlash(path), true
}

// projectReadBoundary is the boundary for a Project-tier call; nil at every
// other tier. Full is untouched and Plan is left alone for now.
//
// Every read is a file read, so the folders the operator added come from the
// fs read rules whatever tool reads. A browser page cannot raise the operator's
// Ask, so for a browser read only folders the operator set to Always allow
// count; a folder set to Ask first is read through the file tools, which ask.
func (p TierPolicy) projectReadBoundary(ctx context.Context, origin Origin, family string) *ReadBoundary {
	if origin.PermissionTier.Tier != seam.PermissionTierProject {
		return nil
	}
	var added []toolperm.AddedFolder
	if p.SecurityRules != nil {
		includeAsk := family != "browser"
		added = toolperm.AddedFolders(p.SecurityRules(), toolperm.SubjectChain("fs", "read", "", ""),
			string(ExecutionContextFrom(ctx).StandingAgentID), includeAsk)
	}
	return NewReadBoundary(origin.WorkspaceRoots, added, CredentialSources{DataRoot: p.DataRoot,
		CodexHome: p.CodexHome, ClaudeCredentialsPath: p.ClaudeCredentialsPath})
}

// ReadBoundaryPolicy is a Policy that also hands the admitted handler the
// boundary it decided with, so the handler checks what it really opens: every
// entry a list or search walks, the file a read or an artifact opens, and the
// page a browser reads.
type ReadBoundaryPolicy interface {
	ReadBoundary(ctx context.Context, origin Origin, family, action string) *ReadBoundary
}

// ReadBoundary implements ReadBoundaryPolicy at the Project tier for fs reads,
// artifacts (which read a source file as fs.read) and the browser (which reads
// pages that may be local files).
func (p TierPolicy) ReadBoundary(ctx context.Context, origin Origin, family, action string) *ReadBoundary {
	switch {
	case family == "fs" && ActionClass(family, action) == ActionRead, family == "artifact", family == "browser":
		return p.projectReadBoundary(ctx, origin, family)
	}
	return nil
}

type readBoundaryKey struct{}

// WithReadBoundary carries the call's read boundary to its handler.
func WithReadBoundary(ctx context.Context, boundary *ReadBoundary) context.Context {
	return context.WithValue(ctx, readBoundaryKey{}, boundary)
}

// ReadBoundaryFrom returns the call's read boundary, or nil when the call has
// none (any tier but Project).
func ReadBoundaryFrom(ctx context.Context) *ReadBoundary {
	boundary, _ := ctx.Value(readBoundaryKey{}).(*ReadBoundary)
	return boundary
}

// Attrs are the verdict's log fields.
func (v ReadVerdict) Attrs() []any {
	return []any{"read_path_class", v.PathClass, "read_rule", v.Rule, "read_cause", v.Cause, "read_resolved_path", boundedTarget(v.Path)}
}
