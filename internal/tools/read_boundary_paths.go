package tools

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jeffpierce/gormlin/internal/appdata"
	credanthropic "github.com/jeffpierce/gormlin/internal/credential/anthropic"
	credcodex "github.com/jeffpierce/gormlin/internal/credential/codex"
	"github.com/jeffpierce/gormlin/internal/ms365layout"
	"github.com/jeffpierce/gormlin/internal/pathid"
)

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
	if !ok {
		info, _ = b.identify(path)
	}
	return info
}

// identify reads what a resolved path leads to now, and has the rest of the
// call decide on the same.
func (b *ReadBoundary) identify(path string) (os.FileInfo, error) {
	info, err := localFS.stat(path)
	if err != nil {
		info = nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stats == nil {
		b.stats = map[string]os.FileInfo{}
	}
	b.stats[path] = info
	return info, err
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

// gitMetadataBySpelling classifies paths below .git without treating repository
// metadata as a credential location. The read boundary still applies normally.
func gitMetadataBySpelling(path string) bool {
	folded := strings.ToLower(filepath.Clean(path))
	for current := folded; ; current = filepath.Dir(current) {
		if strings.EqualFold(filepath.Base(current), ".git") {
			return true
		}
		if filepath.Dir(current) == current {
			break
		}
	}
	return false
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
		inHome("AppData", "Local", "Microsoft", "Vault"), inHome("AppData", "Local", "Microsoft", "Protect"))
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
func FileURLPath(raw string) (string, bool, error) {
	value := strings.TrimSpace(raw)
	if len(value) >= len("view-source:") && strings.EqualFold(value[:len("view-source:")], "view-source:") {
		value = strings.TrimSpace(value[len("view-source:"):])
	}
	parsed, err := url.Parse(value)
	if err != nil {
		if strings.HasPrefix(strings.ToLower(value), "file:") {
			return "", true, err
		}
		return "", false, nil
	}
	if !strings.EqualFold(parsed.Scheme, "file") {
		return "", false, nil
	}
	path := parsed.Path
	if parsed.Opaque != "" {
		path, err = url.PathUnescape(parsed.Opaque)
		if err != nil {
			return "", true, err
		}
		if !filepath.IsAbs(path) {
			if len(path) >= 3 && path[1] == ':' && (path[2] == '/' || path[2] == '\\') {
				// filepath.IsAbs recognizes drive roots on Windows; this branch
				// keeps the drive form explicit in tests on other hosts too.
			} else {
				return "", true, errors.New("opaque file URL does not name an absolute local path")
			}
		}
		return filepath.FromSlash(path), true, nil
	}
	if parsed.Host != "" && !strings.EqualFold(parsed.Host, "localhost") {
		// file://server/share/x is a network share.
		return `\\` + parsed.Host + filepath.FromSlash(path), true, nil
	}
	if len(path) >= 3 && path[0] == '/' && path[2] == ':' {
		path = path[1:] // file:///C:/x
	}
	if path == "" {
		return "", true, errors.New("file URL does not name a local path")
	}
	return filepath.FromSlash(path), true, nil
}

// projectReadBoundary is the boundary for a Project-tier call; nil at every
// other tier. Full is untouched and Plan is left alone for now.
//
// Every read is a file read, so the folders the operator added come from the
// fs read rules whatever tool reads. A browser page cannot raise the operator's
// Ask, so for a browser read only folders the operator set to Always allow
// count; a folder set to Ask first is read through the file tools, which ask.
