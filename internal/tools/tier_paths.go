package tools

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// Why a Project-tier write target is refused (tierRefusalSentence matches them).
const (
	writeTargetProtected = "workspace write target is protected"
	writeTargetOutside   = "workspace write target is outside this conversation's workspace"
)

func projectWriteAllowed(roots []string, resource Resource) (bool, string) {
	paths := []string{resource.Primary}
	if resource.Secondary != "" {
		paths = append(paths, resource.Secondary)
	}
	for _, raw := range paths {
		if projectWriteGitMetadataSpelling(raw, roots) {
			return false, writeTargetProtected
		}
		path, unresolvedEntry, resolveErr := resolveProjectWritePath(raw, roots)
		if resolveErr != nil {
			if unresolvedEntry == "" {
				return false, writeTargetOutside
			}
			return false, "workspace write target could not be resolved (entry " + unresolvedEntry + ": " + resolveErr.Error() + ")"
		}
		if projectWriteGitMetadataSpelling(path, roots) {
			return false, writeTargetProtected
		}
		if !withinAnyRoot(path, roots) {
			return false, writeTargetOutside
		}
	}
	return true, "workspace write is inside this conversation's workspace"
}

// projectWriteGitMetadataSpelling checks one path spelling for Git metadata.
// Unlike read classification, the lexical check works even when resolving a
// dangling or looping link fails.
func projectWriteGitMetadataSpelling(raw string, roots []string) bool {
	path := raw
	if path == "" && len(roots) > 0 {
		path = roots[0]
	}
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, strings.TrimLeft(strings.TrimPrefix(path, "~"), `/\`))
		}
	}
	if !filepath.IsAbs(path) && len(roots) > 0 {
		path = filepath.Join(roots[0], path)
	}
	if absolute, err := filepath.Abs(filepath.Clean(path)); err == nil {
		path = absolute
	}
	if gitMetadataBySpelling(path) {
		return true
	}
	if runtime.GOOS == "windows" {
		for _, segment := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
			if strings.EqualFold(strings.TrimRight(segment, ". "), ".git") {
				return true
			}
		}
	}
	return false
}

func (p TierPolicy) projectWriteCredentialRefusal(ctx context.Context, origin Origin, family, action string, resource Resource) (ReadVerdict, string, string, bool) {
	boundary, _ := ctx.Value(tierReadBoundaryKey{}).(*ReadBoundary)
	if boundary == nil {
		boundary = p.projectReadBoundary(ctx, origin, family)
	}
	paths := []string{resource.Primary}
	if resource.Secondary != "" {
		paths = append(paths, resource.Secondary)
	}
	verdicts := make([]ReadVerdict, len(paths))
	for i, raw := range paths {
		verdicts[i] = boundary.decisionVerdict(raw)
	}
	classAt := func(index int) string {
		if index >= len(verdicts) {
			return ""
		}
		return verdicts[index].PathClass
	}
	sourceClass, destinationClass := classAt(0), classAt(1)
	for _, verdict := range verdicts {
		if verdict.Rule == ReadRuleCredential {
			return verdict, sourceClass, destinationClass, true
		}
	}
	return ReadVerdict{}, sourceClass, destinationClass, false
}

func projectExecAllowed(roots []string, resource Resource) (bool, string) {
	cwd := resource.Secondary
	if cwd == "" && len(roots) > 0 {
		cwd = roots[0]
	}
	path, err := resolveResourcePath(cwd, roots)
	if err == nil && withinAnyRoot(path, roots) {
		return true, "exec cwd is inside this conversation's workspace"
	}
	return false, "project tier requires exec cwd inside this conversation's workspace"
}

func resolveResourcePath(raw string, roots []string) (string, error) {
	if raw == "" {
		if len(roots) == 0 {
			return "", os.ErrNotExist
		}
		raw = roots[0]
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		raw = filepath.Join(home, strings.TrimLeft(strings.TrimPrefix(raw, "~"), `/\`))
	}
	if !filepath.IsAbs(raw) {
		if len(roots) == 0 {
			return "", os.ErrNotExist
		}
		raw = filepath.Join(roots[0], raw)
	}
	return resolveWithExistingAncestor(raw)
}

// resolveProjectWritePath follows existing parent entries with the same
// EvalSymlinks behavior used by the filesystem mutation tool. If a parent
// exists but cannot be resolved, the write is refused instead of falling back
// to the typed path spelling. An unresolved final entry retains the existing
// lenient handling, except a link chain beyond the local resolver limit is
// refused because the filesystem resolver cannot safely establish its target.
func resolveProjectWritePath(raw string, roots []string) (string, string, error) {
	if raw == "" {
		if len(roots) == 0 {
			return "", "", os.ErrNotExist
		}
		raw = roots[0]
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, "~"+string(filepath.Separator)) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", "", err
		}
		raw = filepath.Join(home, strings.TrimLeft(strings.TrimPrefix(raw, "~"), "/"+string(filepath.Separator)))
	}
	if !filepath.IsAbs(raw) {
		if len(roots) == 0 {
			return "", "", os.ErrNotExist
		}
		raw = filepath.Join(roots[0], raw)
	}
	absolute, err := filepath.Abs(filepath.Clean(raw))
	if err != nil {
		return "", absolute, err
	}

	volume := filepath.VolumeName(absolute)
	current := volume + string(filepath.Separator)
	parts := strings.Split(strings.Trim(absolute[len(volume):], "/"+string(filepath.Separator)), string(filepath.Separator))
	for _, part := range parts[:max(0, len(parts)-1)] {
		if part == "" || part == "." {
			continue
		}
		entry := filepath.Join(current, part)
		resolved, resolveErr := filepath.EvalSymlinks(entry)
		if resolveErr == nil {
			current = resolved
			continue
		}
		if _, statErr := os.Lstat(entry); statErr == nil || !errors.Is(statErr, os.ErrNotExist) {
			if localResolved, localErr := pathid.ResolveLocal(entry); localErr == nil {
				current = localResolved
				continue
			} else {
				return "", entry, func() error {
					if resolveErr.Error() == localErr.Error() {
						return resolveErr
					}
					return errors.New(resolveErr.Error() + "; " + localErr.Error())
				}()
			}
		}
		// Once an ancestor is absent, every later component is a new name.
		break
	}

	if resolved, resolveErr := filepath.EvalSymlinks(absolute); resolveErr == nil {
		return resolved, "", nil
	} else if localResolved, localErr := pathid.ResolveLocal(absolute); localErr == nil {
		return localResolved, "", nil
	} else if strings.Contains(strings.ToLower(localErr.Error()), "too many links") {
		return "", absolute, errors.Join(resolveErr, localErr)
	}
	// The final entry may be dangling or otherwise unfollowable; preserve the
	// established lexical Git check and lenient containment behavior for it.
	resolved, resolveErr := resolveResourcePath(raw, roots)
	return resolved, "", resolveErr
}

func resolveWithExistingAncestor(raw string) (string, error) {
	return pathid.ResolveLenient(raw)
}

func withinAnyRoot(path string, roots []string) bool {
	for _, root := range roots {
		resolvedRoot, err := resolveWithExistingAncestor(root)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(resolvedRoot, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func boundedResource(resource Resource) Resource {
	resource.Primary = boundedTarget(resource.Primary)
	resource.Secondary = boundedTarget(resource.Secondary)
	return resource
}

func boundedTarget(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if parsed, err := url.Parse(value); err == nil && len(parsed.Scheme) > 1 { // one letter is a Windows drive, not a scheme
		if parsed.Host != "" {
			value = parsed.Scheme + "://" + parsed.Host
		} else {
			value = parsed.Scheme + ":<target>"
		}
	}
	if len(value) > 240 {
		value = value[:240] + "…"
	}
	return value
}
