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
	"github.com/jeffpierce/gormlin/internal/ms365layout"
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
	// enrolledErr is why the enrolled credential files could not be listed;
	// every read is then refused, because none can be shown not to be one.
	enrolledErr error

	mu    sync.Mutex
	stats map[string]os.FileInfo // per call: ancestors looked at, nil when missing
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
		return ReadVerdict{Path: lexical, PathClass: ReadPathLinkOutside, Rule: ReadRuleBoundary, Cause: err.Error(),
			Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and " + quoted(raw) + " is a link that leads to a network location, which is not opened"}
	}
	if err != nil {
		return ReadVerdict{PathClass: ReadPathUnresolvable, Rule: ReadRuleBoundary, Cause: err.Error(),
			Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and a link in " + quoted(raw) + " could not be followed to check where it leads"}
	}
	return b.decide(raw, lexical, resolved, true)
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

func credentialVerdict(resolved, class string) ReadVerdict {
	return ReadVerdict{Path: resolved, PathClass: class, Rule: ReadRuleCredential,
		Cause:  "the resolved path is inside a credential location (" + class + ")",
		Reason: readRefusalPrefix + "no credential locations, and the requested path is inside one (" + credentialClassWords(class) + ")"}
}

// CheckEntry decides one entry a list or search walk meets, before the walk
// descends into it or reads it. parent is the verdict of the folder holding
// it, and info is the entry's own metadata (not followed), read through that
// folder's verified handle. A plain file or folder inside an allowed folder is
// inside it too, so only the credential list is checked; a link, a junction,
// any other reparse point or an entry with no metadata is resolved and
// checked in full.
func (b *ReadBoundary) CheckEntry(parent ReadVerdict, path string, info fs.FileInfo) ReadVerdict {
	if !parent.Allowed || info == nil || info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 || pathid.IsReparsePoint(info) {
		return b.Check(path)
	}
	resolved := filepath.Join(parent.Path, info.Name())
	for _, spelling := range []string{resolved, path} {
		if class, ok := b.credentialBySpelling(spelling); ok {
			return credentialVerdict(resolved, class)
		}
	}
	for _, root := range b.credentials {
		if root.info != nil && os.SameFile(info, root.info) {
			return credentialVerdict(resolved, root.class)
		}
	}
	return ReadVerdict{Allowed: true, Path: resolved, PathClass: parent.PathClass, Rule: parent.Rule, Cause: parent.Cause}
}

// DirHandle is a folder a walk enumerates, held open and proven inside the
// boundary by the operating system's own path for its handle. Everything the
// walk reads below it (the folder's entries, their metadata, the files and
// folders it opens) is reached through this handle, never by name again, so a
// folder swapped for a link after the check is not followed.
type DirHandle struct {
	boundary *ReadBoundary
	root     *os.Root
	verdict  ReadVerdict
}

// OpenDir opens an allowed verdict's folder and proves the handle.
func (b *ReadBoundary) OpenDir(verdict ReadVerdict, raw string) (*DirHandle, ReadVerdict, error) {
	root, err := localFS.openRoot(verdict.Path)
	if errors.Is(err, pathid.ErrNetworkPath) {
		return nil, networkAtOpenVerdict(raw, verdict.Path, err), nil
	}
	if errors.Is(err, pathid.ErrPathChanged) {
		return nil, changedVerdict(raw, verdict.Path, err.Error()), nil
	}
	if err != nil {
		return nil, verdict, err
	}
	return b.proveDir(root, verdict, raw)
}

func (b *ReadBoundary) proveDir(root *os.Root, verdict ReadVerdict, raw string) (*DirHandle, ReadVerdict, error) {
	self, err := root.Open(".")
	if err != nil {
		_ = root.Close()
		return nil, verdict, err
	}
	opened, ok := b.confirmOpen(self, raw, verdict)
	_ = self.Close()
	if !ok {
		_ = root.Close()
		return nil, opened, nil
	}
	return &DirHandle{boundary: b, root: root, verdict: verdict}, verdict, nil
}

// Verdict is the decision the folder was opened on.
func (d *DirHandle) Verdict() ReadVerdict { return d.verdict }

// ReadDir lists the folder through its handle.
func (d *DirHandle) ReadDir() ([]fs.DirEntry, error) {
	self, err := d.root.Open(".")
	if err != nil {
		return nil, err
	}
	defer self.Close()
	return self.ReadDir(-1)
}

// Lstat reads an entry's own metadata through the folder's handle.
func (d *DirHandle) Lstat(name string) (fs.FileInfo, error) { return d.root.Lstat(name) }

// OpenSubdir opens the entry name, a plain folder, through this folder's
// handle and proves the new handle. A refusal is a nil handle and nil error.
func (d *DirHandle) OpenSubdir(name, raw string, verdict ReadVerdict) (*DirHandle, ReadVerdict, error) {
	sub, err := d.root.OpenRoot(name)
	if err != nil {
		return nil, verdict, err
	}
	return d.boundary.proveDir(sub, verdict, raw)
}

// OpenFile opens the entry name through this folder's handle and confirms the
// open file, as OpenVerdict does. A refusal is a nil file and nil error.
func (d *DirHandle) OpenFile(name, raw string, verdict ReadVerdict) (*os.File, ReadVerdict, error) {
	file, err := d.root.Open(name)
	if err != nil {
		return nil, verdict, err
	}
	if opened, ok := d.boundary.confirmOpen(file, raw, verdict); !ok {
		_ = file.Close()
		return nil, opened, nil
	}
	return file, verdict, nil
}

// Close releases the folder's handle.
func (d *DirHandle) Close() error { return d.root.Close() }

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
	file, err := localFS.open(verdict.Path)
	if errors.Is(err, pathid.ErrNetworkPath) {
		return nil, networkAtOpenVerdict(raw, verdict.Path, err), nil
	}
	if errors.Is(err, pathid.ErrPathChanged) {
		return nil, changedVerdict(raw, verdict.Path, err.Error()), nil
	}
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
	final, err := finalPathOf(file)
	if err != nil && !errors.Is(err, pathid.ErrUnsupported) {
		// The platform can name an open file and failed to: the open is not
		// proven, so it is refused, never decided by the weaker check below.
		return changedVerdict(raw, verdict.Path, "the operating system could not name the opened file, so it was not proven inside the boundary: "+err.Error()), false
	}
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

// networkAtOpenVerdict is a path that passed the check and, by the time it was
// opened, led through a link to a network location: the walk refused the hop
// before anything there was opened.
func networkAtOpenVerdict(raw, path string, err error) ReadVerdict {
	return ReadVerdict{Path: path, PathClass: ReadPathLinkOutside, Rule: ReadRuleBoundary,
		Cause: "the path changed between the check and the open: " + err.Error(),
		Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and " + quoted(raw) +
			" changed while it was being opened and now leads to a network location, which is not opened"}
}

func changedVerdict(raw, path, cause string) ReadVerdict {
	return ReadVerdict{Path: path, PathClass: ReadPathLinkOutside, Rule: ReadRuleBoundary, Cause: cause,
		Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and " + quoted(raw) + " changed while it was being opened and now leads outside them"}
}

func (b *ReadBoundary) stat(path string, cached bool) os.FileInfo {
	if !cached {
		info, err := localFS.stat(path)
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
	info, err := localFS.stat(path)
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

// untouchable is a Windows device path (\\.\ or \\?\), or a network share
// or a drive letter mapped to one, outside every folder: it is refused
// without being resolved.
func (b *ReadBoundary) untouchable(lexical string) bool {
	if runtime.GOOS != "windows" || !strings.HasPrefix(lexical, `\\`) && !pathid.IsNetworkPath(lexical) {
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
func credentialLocations(sources CredentialSources) ([]credentialRoot, error) {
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
	// Every enabled source enrolled with the credential authority: an
	// observer reads its saved file locator, whatever the config says now.
	var enrolledErr error
	if sources.EnrolledFiles != nil {
		var enrolled []string
		enrolled, enrolledErr = sources.EnrolledFiles()
		add(ReadPathCloudCredentials, enrolled...)
	}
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
	add(ReadPathGormlinData, ms365layout.CredentialLocations(dataRoot)...)
	return out, enrolledErr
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
		CodexHome: p.CodexHome, ClaudeCredentialsPath: p.ClaudeCredentialsPath, EnrolledFiles: p.EnrolledCredentialFiles})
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

// RefusalReason names the boundary and path class in the typed tool error.
func (v ReadVerdict) RefusalReason() string {
	return v.Reason + " (" + v.Rule + ", " + v.PathClass + ")"
}

// Attrs are the verdict's log fields.
func (v ReadVerdict) Attrs() []any {
	attrs := []any{"read_path_class", v.PathClass, "read_rule", v.Rule, "read_cause", v.Cause}
	if !v.Allowed {
		return append(attrs, "effect", "requested content withheld")
	}
	return append(attrs, "read_resolved_path", boundedTarget(v.Path))
}

// localFS is how the boundary reaches a path it has not opened yet: through
// the hop walk, every link proven local before it is followed, and what was
// proven opened through the walk's own handle, never by name again. Tests
// replace it to prove every reach goes this way.
var localFS = struct {
	resolve  func(string) (string, error)
	open     func(string) (*os.File, error)
	openRoot func(string) (*os.Root, error)
	stat     func(string) (fs.FileInfo, error)
	lstat    func(string) (fs.FileInfo, error)
}{pathid.ResolveLocal, pathid.OpenLocal, pathid.OpenRootLocal, pathid.StatLocal, pathid.LstatLocal}

// Stat reads a path's metadata the way the boundary reaches every path: every
// link on the way proven local before it is followed. It decides nothing; the
// read tools use it for the metadata they read around a check.
func (b *ReadBoundary) Stat(path string) (fs.FileInfo, error) { return localFS.stat(path) }

// Lstat is Stat for the entry itself, not followed.
func (b *ReadBoundary) Lstat(path string) (fs.FileInfo, error) { return localFS.lstat(path) }

// finalPathOf names an open file; tests replace it to prove the boundary
// fails closed when the native answer errors.
var finalPathOf = pathid.FinalPath
