package credentialpaths

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// sharedGitFolder is the git folder a linked worktree at root shares with its
// main repository, or the reason there is none to share. Both are empty when
// root has no .git file. link is the folder as git will reach it, when the .git
// file spells it through a link.
//
// A command can rewrite the project's own .git file, so what that file names is
// only a claim. It counts when <common>/worktrees/<id>, outside the project
// where no Project command writes, names this project's .git in return. Every
// path is reached through links proven local, so a claim cannot make the host
// contact a network share. No git process runs: git would obey the claim.
func sharedGitFolder(root string) (common, link, refused string) {
	dotGit := filepath.Join(root, ".git")
	info, err := pathid.LstatLocal(dotGit)
	switch {
	case errors.Is(err, fs.ErrNotExist) || err == nil && info.IsDir():
		return "", "", ""
	case err != nil:
		return "", "", "dot_git_unreadable"
	case !info.Mode().IsRegular():
		return "", "", "dot_git_is_a_link"
	}
	line, ok := pointerFile(dotGit)
	claim, found := strings.CutPrefix(line, "gitdir:")
	if claim = strings.TrimSpace(claim); !ok || !found || claim == "" {
		return "", "", "dot_git_has_no_gitdir"
	}
	claim = against(root, claim)
	if pathid.IsNetworkPath(claim) {
		return "", "", "gitdir_on_a_network_location" // refused before it is contacted
	}
	admin, err := pathid.ResolveLocal(claim)
	if errors.Is(err, pathid.ErrNetworkPath) {
		return "", "", "gitdir_on_a_network_location"
	}
	if err != nil {
		return "", "", "gitdir_unreadable"
	}
	if withinBoundaryPath(admin, root) {
		return "", "", "gitdir_inside_the_project" // a command could have written it
	}
	// A submodule (.git/modules/<name>) and a separate git folder end here.
	if !strings.EqualFold(filepath.Base(filepath.Dir(admin)), "worktrees") {
		return "", "", "gitdir_is_not_a_linked_worktree"
	}
	common = filepath.Dir(filepath.Dir(admin))
	if named, ok := pointerFile(filepath.Join(admin, "commondir")); !ok || !sameFolder(against(admin, named), common) {
		return "", "", "commondir_names_another_folder"
	}
	back, ok := pointerFile(filepath.Join(admin, "gitdir"))
	if !ok {
		return "", "", "gitdir_back_pointer_missing"
	}
	if back = against(admin, back); !strings.EqualFold(filepath.Base(back), ".git") || !sameFolder(filepath.Dir(back), root) {
		return "", "", "gitdir_back_pointer_names_other_checkout"
	}
	// What git itself asks of a git folder; a folder that merely holds one
	// named worktrees is not one.
	head, headErr := pathid.LstatLocal(filepath.Join(common, "HEAD"))
	objects, objectsErr := pathid.StatLocal(filepath.Join(common, "objects"))
	refs, refsErr := pathid.StatLocal(filepath.Join(common, "refs"))
	if headErr != nil || head.IsDir() || objectsErr != nil || !objects.IsDir() || refsErr != nil || !refs.IsDir() {
		return "", "", "common_folder_is_not_a_git_folder"
	}
	common, _, err = localPath(common)
	if err != nil {
		return "", "", "common_folder_unreadable"
	}
	home, err := os.UserHomeDir()
	if err != nil || filepath.Dir(common) == common || withinBoundaryPath(home, common) {
		return "", "", "common_folder_holds_the_user_profile"
	}
	if spelled := filepath.Dir(filepath.Dir(claim)); spelled != common && sameFolder(spelled, common) {
		link = spelled
	}
	return common, link, ""
}

// pointerFile is the one line of a small file git keeps a path in.
func pointerFile(path string) (string, bool) {
	// Looked at first: opening a pipe would wait for a writer.
	if info, err := pathid.StatLocal(path); err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	file, err := pathid.OpenLocal(path)
	if err != nil {
		return "", false
	}
	defer file.Close()
	const limit = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	line := strings.TrimSpace(string(raw))
	return line, err == nil && len(raw) <= limit && line != "" && !strings.ContainsAny(line, "\r\n\x00")
}

// against is path, taken from dir when it is relative, as git takes it.
func against(dir, path string) string {
	path = filepath.FromSlash(path)
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}

// sameFolder compares the folders themselves, so links, junctions, letter case
// and 8.3 names make no difference.
func sameFolder(a, b string) bool {
	if pathid.IsNetworkPath(a) || pathid.IsNetworkPath(b) {
		return false
	}
	first, err := pathid.StatLocal(a)
	if err != nil {
		return false
	}
	second, err := pathid.StatLocal(b)
	return err == nil && first.IsDir() && os.SameFile(first, second)
}
