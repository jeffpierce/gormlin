package tools

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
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

// credentialLocations is the one list of places the Project tier never reads
// (credentialpaths), which commands are held to as well.
func credentialLocations(sources CredentialSources) ([]credentialRoot, error) {
	locations, err := credentialpaths.Locations(sources)
	out := make([]credentialRoot, 0, len(locations))
	for _, location := range locations {
		out = append(out, credentialRoot{path: location.Path, class: location.Class})
	}
	return out, err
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
