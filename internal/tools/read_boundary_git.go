package tools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// ReadPathGitOutside is a repository whose history is kept outside the
// project folder and every added folder.
const ReadPathGitOutside = "git_repository_outside"

// projectRepository is where one repository keeps its history, each path
// resolved and checked. Git is given these paths instead of looking the
// repository up again.
type projectRepository struct{ root, gitDir, commonDir, objects string }

type projectRepositoryKey struct{}

// WithProjectRepository checks, for a Project-tier call, that the history of
// the repository checked out at root may be read, and has GitEnvironment bind
// the call's Git commands to it. History is not a file with a path: a .git
// file, a commondir file, an alternates file or a link can each name another
// repository on the machine. With no boundary ctx is returned as it is.
func WithProjectRepository(ctx context.Context, module, action, root string) (context.Context, error) {
	boundary := ReadBoundaryFrom(ctx)
	if boundary == nil {
		return ctx, nil
	}
	repository, err := boundary.repository(root)
	if err != nil {
		return ctx, RefuseProjectRead(ctx, module, action, repositoryVerdict(root, err))
	}
	slog.DebugContext(ctx, "project repository checked", "module", module, "action", action,
		"operation_id", string(ExecutionContextFrom(ctx).OperationID), "root", repository.root, "git_dir", repository.gitDir, "common_dir", repository.commonDir)
	return context.WithValue(ctx, projectRepositoryKey{}, repository), nil
}

// ConfirmProjectRepository repeats the check once the history was read and
// before anything is kept of it: a file that names another repository, put
// there meanwhile, withholds what was read.
func ConfirmProjectRepository(ctx context.Context, module, action string) error {
	checked, bound := ctx.Value(projectRepositoryKey{}).(projectRepository)
	if !bound {
		return nil
	}
	now, err := ReadBoundaryFrom(ctx).repository(checked.root)
	if err == nil && now != checked {
		err = errors.New("its .git now leads to another repository than the one checked")
	}
	if err != nil {
		return RefuseProjectRead(ctx, module, action, repositoryVerdict(checked.root, err))
	}
	return nil
}

// GitEnvironment is environ for a Git command of this call: bound to the
// repository that was checked, if one was, and kept from fetching objects it
// lacks from wherever the repository's configuration says.
func GitEnvironment(ctx context.Context, environ []string) []string {
	repository, bound := ctx.Value(projectRepositoryKey{}).(projectRepository)
	if !bound {
		return environ
	}
	out := make([]string, 0, len(environ)+8)
	for _, entry := range environ {
		if !strings.HasPrefix(strings.ToUpper(entry), "GIT_") {
			out = append(out, entry)
		}
	}
	return append(out, "GIT_DIR="+repository.gitDir, "GIT_COMMON_DIR="+repository.commonDir, "GIT_OBJECT_DIRECTORY="+repository.objects,
		"GIT_WORK_TREE="+repository.root, "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=none", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
}

func repositoryVerdict(root string, cause error) ReadVerdict {
	return ReadVerdict{Path: root, PathClass: ReadPathGitOutside, Rule: ReadRuleBoundary, Cause: cause.Error(),
		Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and the Git history of " + quoted(root) + " is not shown to be kept there: " + cause.Error()}
}

func (b *ReadBoundary) repository(root string) (projectRepository, error) {
	out := projectRepository{root: root}
	pointer := filepath.Join(root, ".git")
	info, err := localFS.stat(pointer)
	if err != nil {
		return out, fmt.Errorf("its .git could not be read: %w", err)
	}
	if !info.IsDir() {
		line, err := readGitPath(pointer, root, "gitdir: ")
		if err != nil {
			return out, err
		}
		pointer = line
	}
	if out.gitDir, err = localFS.resolve(pointer); err != nil {
		return out, fmt.Errorf("its Git folder could not be followed: %w", err)
	}
	out.commonDir = out.gitDir
	common, err := readGitPath(filepath.Join(out.gitDir, "commondir"), out.gitDir, "")
	if err == nil {
		out.commonDir, err = localFS.resolve(common)
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return out, fmt.Errorf("its shared Git folder could not be followed: %w", err)
	}
	gitDir, shared := b.Check(out.gitDir), b.Check(out.commonDir)
	if gitDir.Rule == ReadRuleCredential || shared.Rule == ReadRuleCredential {
		return out, errors.New("its Git folder is in a credential location")
	}
	if !gitDir.Allowed || !shared.Allowed {
		if err := b.linkedWorktree(out); err != nil {
			return out, fmt.Errorf("its Git folder is outside them, and %w", err)
		}
	}
	if out.objects, err = localFS.resolve(filepath.Join(out.commonDir, "objects")); err != nil {
		return out, fmt.Errorf("its objects could not be followed: %w", err)
	}
	return out, b.objectStore(out.objects, out.commonDir, 0)
}

// linkedWorktree proves that a repository outside the boundary has a linked
// worktree at root: root's Git folder is one of the repository's own worktree
// records, and that record names root. Only someone who can write in the
// repository makes such a record, as Gormlin does for each worker; a .git file
// in the project is not enough.
func (b *ReadBoundary) linkedWorktree(repository projectRepository) error {
	notLinked := errors.New("it has no linked worktree here")
	records := filepath.Dir(repository.gitDir)
	owner, ownerErr := localFS.stat(filepath.Dir(records))
	common, commonErr := localFS.stat(repository.commonDir)
	if ownerErr != nil || commonErr != nil || filepath.Base(records) != "worktrees" || !os.SameFile(owner, common) {
		return notLinked
	}
	back, err := readGitPath(filepath.Join(repository.gitDir, "gitdir"), repository.gitDir, "")
	if err != nil || filepath.Base(back) != ".git" {
		return notLinked
	}
	recorded, recordedErr := localFS.stat(filepath.Dir(back))
	root, rootErr := localFS.stat(repository.root)
	if recordedErr != nil || rootErr != nil || !os.SameFile(recorded, root) {
		return errors.New("its worktree record is for another folder")
	}
	if !b.Check(repository.root).Allowed {
		return errors.New("the worktree itself is outside them")
	}
	return nil
}

// objectStore checks that every object Git can read from objects is kept in
// the repository's own folder or inside the boundary: the folder itself, each
// link in it, and each store its alternates file adds.
func (b *ReadBoundary) objectStore(objects, commonDir string, depth int) error {
	contained := func(path string) (string, error) {
		resolved, err := localFS.resolve(path)
		if err != nil {
			return "", fmt.Errorf("a link in its objects could not be followed: %w", err)
		}
		if verdict := b.Check(resolved); !verdict.Allowed && (verdict.Rule == ReadRuleCredential || !pathid.CoversWith(commonDir, resolved, localFS.stat)) {
			return "", fmt.Errorf("its objects are partly kept outside them, in %s", quoted(resolved))
		}
		return resolved, nil
	}
	if _, err := contained(objects); err != nil {
		return err
	}
	if depth > 5 { // Git's own limit
		return errors.New("its alternates files are nested too deep")
	}
	store, err := localFS.openRoot(objects)
	if err != nil {
		return fmt.Errorf("its objects could not be opened: %w", err)
	}
	defer store.Close()
	folders, err := listDir(store.Open("."))
	if err != nil {
		return fmt.Errorf("its objects could not be listed: %w", err)
	}
	for _, folder := range folders { // Git reads no deeper than the files in these
		var files []fs.DirEntry
		path := filepath.Join(objects, folder.Name())
		switch {
		case folder.Type().IsRegular():
			continue
		case folder.IsDir():
			files, err = listDir(store.Open(folder.Name()))
			if errors.Is(err, fs.ErrNotExist) {
				continue // Git repacked it away
			}
		default:
			if path, err = contained(path); err != nil {
				return err
			}
			if info, statErr := localFS.stat(path); statErr != nil || !info.IsDir() {
				continue
			}
			files, err = listDir(localFS.open(path))
		}
		if err != nil {
			return fmt.Errorf("its objects could not be listed: %w", err)
		}
		for _, file := range files {
			if !file.Type().IsRegular() && !file.IsDir() {
				if _, err := contained(filepath.Join(path, file.Name())); err != nil {
					return err
				}
			}
		}
	}
	raw, err := readLocalFile(filepath.Join(objects, "info", "alternates"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("its alternates file could not be read: %w", err)
	}
	for _, line := range strings.Split(raw, "\n") {
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '"' {
			return errors.New("its alternates file quotes a path, which is not read here")
		}
		if !filepath.IsAbs(line) {
			line = filepath.Join(objects, line)
		}
		other, err := localFS.resolve(line)
		if err != nil {
			return fmt.Errorf("its alternates could not be followed: %w", err)
		}
		if _, err := localFS.stat(other); errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("its alternates file names %s, which does not exist", quoted(other))
		}
		if err := b.objectStore(other, commonDir, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// readGitPath reads one of Git's one-line path files; a relative path starts
// at base.
func readGitPath(file, base, prefix string) (string, error) {
	raw, err := readLocalFile(file)
	if err != nil {
		return "", err
	}
	path, ok := strings.CutPrefix(strings.TrimRight(raw, "\r\n"), prefix)
	if !ok || path == "" {
		return "", fmt.Errorf("%s does not name a Git folder", quoted(file))
	}
	if path = filepath.FromSlash(path); !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	return path, nil
}

func readLocalFile(path string) (string, error) {
	const limit = 64 << 10
	file, err := localFS.open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && len(raw) > limit {
		err = fmt.Errorf("%s is too large", quoted(path))
	}
	return string(raw), err
}

func listDir(folder *os.File, err error) ([]fs.DirEntry, error) {
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	return folder.ReadDir(-1)
}
