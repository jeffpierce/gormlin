package credentialpaths

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// linkedWorktree lays out by hand what git worktree add makes: a shared git
// folder, one registration in it and the project that points at it.
func linkedWorktree(t *testing.T) (project, common, admin string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project, common = filepath.Join(base, "a long project name"), filepath.Join(base, "a long main name", ".git")
	admin = filepath.Join(common, "worktrees", "one")
	for _, dir := range []string{project, admin, filepath.Join(common, "objects"), filepath.Join(common, "refs")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put(t, filepath.Join(common, "HEAD"), "ref: refs/heads/main\n")
	put(t, filepath.Join(project, ".git"), "gitdir: "+filepath.ToSlash(admin)+"\n")
	put(t, filepath.Join(admin, "commondir"), "../..\n")
	put(t, filepath.Join(admin, "gitdir"), filepath.ToSlash(filepath.Join(project, ".git"))+"\n")
	return project, common, admin
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSharedGitFolderNeedsTheRepositoryToConfirm(t *testing.T) {
	remove := func(t *testing.T, path string) {
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		name, cause string
		change      func(t *testing.T, project, common, admin string)
	}{
		{"as git writes it", "", func(*testing.T, string, string, string) {}},
		{"no line end", "", func(t *testing.T, project, _, admin string) { put(t, filepath.Join(project, ".git"), "gitdir:"+admin) }},
		{"not a pointer", "dot_git_has_no_gitdir", func(t *testing.T, project, _, admin string) { put(t, filepath.Join(project, ".git"), admin) }},
		{"two lines", "dot_git_has_no_gitdir", func(t *testing.T, project, _, admin string) {
			put(t, filepath.Join(project, ".git"), "gitdir: "+admin+"\ngitdir: "+admin)
		}},
		{"no registration", "commondir_names_another_folder", func(t *testing.T, _, _, admin string) { remove(t, admin) }},
		{"another common folder", "commondir_names_another_folder", func(t *testing.T, project, _, admin string) {
			put(t, filepath.Join(admin, "commondir"), filepath.Dir(project))
		}},
		{"no answer", "gitdir_back_pointer_missing", func(t *testing.T, _, _, admin string) { remove(t, filepath.Join(admin, "gitdir")) }},
		{"answer names another checkout", "gitdir_back_pointer_names_other_checkout", func(t *testing.T, _, common, admin string) {
			put(t, filepath.Join(admin, "gitdir"), filepath.Join(filepath.Dir(common), ".git"))
		}},
		{"answer names another file here", "gitdir_back_pointer_names_other_checkout", func(t *testing.T, project, _, admin string) {
			put(t, filepath.Join(admin, "gitdir"), filepath.Join(project, "git"))
		}},
		{"not a git folder", "common_folder_is_not_a_git_folder", func(t *testing.T, _, common, _ string) { remove(t, filepath.Join(common, "objects")) }},
		{"holds the user profile", "common_folder_holds_the_user_profile", func(t *testing.T, _, common, _ string) {
			t.Setenv("HOME", filepath.Join(common, "home"))
			t.Setenv("USERPROFILE", filepath.Join(common, "home"))
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			project, common, admin := linkedWorktree(t)
			test.change(t, project, common, admin)
			got, _, cause := sharedGitFolder(project)
			if cause != test.cause || (cause == "") != (got == common) {
				t.Fatalf("got %q cause %q, want cause %q", got, cause, test.cause)
			}
		})
	}
}

// A project folder can itself be named like a registration. What a command
// writes into it must not hand it the folder two levels up.
func TestSharedGitFolderIgnoresARegistrationInTheProject(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(base, "worktrees", "mine")
	for _, dir := range []string{project, filepath.Join(base, "objects"), filepath.Join(base, "refs")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put(t, filepath.Join(base, "HEAD"), "ref: refs/heads/main\n")
	put(t, filepath.Join(project, ".git"), "gitdir: .\n")
	put(t, filepath.Join(project, "commondir"), "../..\n")
	put(t, filepath.Join(project, "gitdir"), ".git\n")
	if got, _, cause := sharedGitFolder(project); got != "" || cause != "gitdir_inside_the_project" {
		t.Fatalf("got %q cause %q", got, cause)
	}
}

func TestSharedGitFolderNeverContactsAShare(t *testing.T) {
	if runtime.GOOS != "windows" {
		return // a path names a share only on Windows
	}
	project, _, admin := linkedWorktree(t)
	for _, claim := range []string{`\\gormlin-test.invalid\share\worktrees\one`, `//gormlin-test.invalid/share/worktrees/one`, `\\?\UNC\gormlin-test.invalid\share\worktrees\one`} {
		put(t, filepath.Join(project, ".git"), "gitdir: "+claim+"\n")
		if got, _, cause := sharedGitFolder(project); got != "" || cause != "gitdir_on_a_network_location" {
			t.Errorf("%s: got %q cause %q", claim, got, cause)
		}
	}
	put(t, filepath.Join(project, ".git"), "gitdir: "+admin+"\n")
	put(t, filepath.Join(admin, "commondir"), `\\gormlin-test.invalid\share`)
	if got, _, cause := sharedGitFolder(project); got != "" || cause != "commondir_names_another_folder" {
		t.Errorf("commondir on a share: got %q cause %q", got, cause)
	}
}
