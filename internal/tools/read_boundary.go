package tools

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jeffpierce/gormlin/internal/appdata"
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
// credential locations. Every path is compared after symlinks, junctions and
// ".." are resolved, so no link leads out.
type ReadBoundary struct {
	folders     []boundaryFolder
	credentials []credentialRoot
	base        string
}

type boundaryFolder struct {
	path, class, rule string
}

type credentialRoot struct {
	path, class string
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
func NewReadBoundary(workspaceRoots []string, added []toolperm.AddedFolder, dataRoot string) *ReadBoundary {
	b := &ReadBoundary{}
	if len(workspaceRoots) > 0 {
		b.base = workspaceRoots[0]
	}
	for _, root := range workspaceRoots {
		if resolved, err := resolveWithExistingAncestor(root); err == nil {
			b.folders = append(b.folders, boundaryFolder{path: resolved, class: ReadPathProject, rule: ReadRuleProjectFolder})
		}
	}
	for _, folder := range added {
		if !filepath.IsAbs(folder.Path) {
			continue // a rule scope is an absolute path; a relative one names no folder
		}
		if resolved, err := resolveWithExistingAncestor(folder.Path); err == nil {
			b.folders = append(b.folders, boundaryFolder{path: resolved, class: ReadPathAddedFolder, rule: folder.RuleKey})
		}
	}
	for _, root := range credentialLocations(dataRoot) {
		if resolved, err := resolveWithExistingAncestor(root.path); err == nil {
			b.credentials = append(b.credentials, credentialRoot{path: resolved, class: root.class})
		}
		// The unresolved spelling is kept too: a credential folder that is
		// itself a link is refused by either name.
		if clean, err := filepath.Abs(filepath.Clean(root.path)); err == nil {
			b.credentials = append(b.credentials, credentialRoot{path: clean, class: root.class})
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
	resolved, err := resolveReadPath(lexical)
	if err != nil {
		return ReadVerdict{PathClass: ReadPathUnresolvable, Rule: ReadRuleBoundary, Cause: err.Error(),
			Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and a link in " + quoted(raw) + " could not be followed to check where it leads"}
	}
	for _, path := range []string{resolved, lexical} {
		if class, ok := b.credentialClass(path); ok {
			return ReadVerdict{Path: resolved, PathClass: class, Rule: ReadRuleCredential,
				Cause:  "the resolved path is inside a credential location (" + class + ")",
				Reason: readRefusalPrefix + "no credential locations, and " + quoted(raw) + " is inside one (" + credentialClassWords(class) + ")"}
		}
	}
	for _, folder := range b.folders {
		if pathWithin(resolved, folder.path) {
			return ReadVerdict{Allowed: true, Path: resolved, PathClass: folder.class, Rule: folder.rule,
				Cause: "the resolved path is inside " + folder.class}
		}
	}
	for _, folder := range b.folders {
		if pathWithin(lexical, folder.path) {
			return ReadVerdict{Path: resolved, PathClass: ReadPathLinkOutside, Rule: ReadRuleBoundary,
				Cause:  "a link inside " + folder.class + " resolves outside every allowed folder",
				Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and " + quoted(raw) + " is a link that leads outside them"}
		}
	}
	return ReadVerdict{Path: resolved, PathClass: ReadPathOutside, Rule: ReadRuleBoundary,
		Cause:  "the resolved path is outside the project folder and every added folder",
		Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and " + quoted(raw) + " is outside them"}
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

// resolveReadPath resolves every link in path. A path that does not exist yet
// resolves through its nearest existing ancestor; an entry that exists but
// cannot be followed (a dangling or unreadable link) is refused rather than
// taken by its name.
func resolveReadPath(path string) (string, error) {
	missing := []string{}
	probe := path
	for {
		resolved, err := filepath.EvalSymlinks(probe)
		if err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return filepath.Clean(resolved), nil
		}
		if _, statErr := os.Lstat(probe); statErr == nil {
			return "", err
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return "", err
		}
		missing = append(missing, filepath.Base(probe))
		probe = parent
	}
}

// credentialClass compares without regard to case: macOS and Windows file
// systems usually ignore case, and ~/.SSH must not slip past ~/.ssh.
func (b *ReadBoundary) credentialClass(path string) (string, bool) {
	folded := strings.ToLower(filepath.Clean(path))
	for _, root := range b.credentials {
		if pathWithin(folded, strings.ToLower(root.path)) {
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
func credentialLocations(dataRoot string) []credentialRoot {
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
		inHome(".aws"), inHome(".azure"), inHome(".config", "gcloud"), inHome(".kube"), inHome(".docker"),
		inHome(".config", "gh"), inHome(".netrc"), inHome("_netrc"), inHome(".git-credentials"))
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
	return out
}

// fileURLPath returns the local path a file: URL (or view-source:file:) names.
func fileURLPath(raw string) (string, bool) {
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
func (p TierPolicy) projectReadBoundary(ctx context.Context, origin Origin, family, action string) *ReadBoundary {
	if origin.PermissionTier.Tier != seam.PermissionTierProject {
		return nil
	}
	var added []toolperm.AddedFolder
	if p.SecurityRules != nil {
		added = toolperm.AddedFolders(p.SecurityRules(), toolperm.SubjectChain(family, action, "", ""), string(ExecutionContextFrom(ctx).StandingAgentID))
	}
	return NewReadBoundary(origin.WorkspaceRoots, added, p.DataRoot)
}

// ReadBoundaryPolicy is a Policy that also hands the admitted fs read handler
// the boundary it decided with, so the handler checks what it really opens:
// every link a search walks into and the folder a list pattern walks.
type ReadBoundaryPolicy interface {
	ReadBoundary(ctx context.Context, origin Origin, family, action string) *ReadBoundary
}

// ReadBoundary implements ReadBoundaryPolicy for fs reads at the Project tier.
func (p TierPolicy) ReadBoundary(ctx context.Context, origin Origin, family, action string) *ReadBoundary {
	if family != "fs" || ActionClass(family, action) != ActionRead {
		return nil
	}
	return p.projectReadBoundary(ctx, origin, family, action)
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
