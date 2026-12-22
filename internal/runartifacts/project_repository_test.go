package runartifacts

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func commitRepository(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitTest(t, dir, "init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, dir, "add", "notes.txt")
	gitTest(t, dir, "-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-qm", "c")
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func linkFolder(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	} else if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// A commit is published from the project's own history only. A .git file, a
// commondir file, an alternates file, a link or a remote to fetch from can
// each name a repository elsewhere; a real linked worktree, whose repository
// is elsewhere because that repository says so, still publishes.
func TestProjectCommitPublishReadsOnlyTheProjectsHistory(t *testing.T) {
	for name, c := range map[string]struct {
		prepare func(t *testing.T, project, outside string)
		served  string // "" is refused
	}{
		"ordinary repository": {func(t *testing.T, project, _ string) { commitRepository(t, project, "PROJECT") }, "PROJECT"},
		"a .git file that names an outside repository": {func(t *testing.T, project, outside string) {
			put(t, filepath.Join(project, ".git"), "gitdir: "+filepath.ToSlash(filepath.Join(outside, ".git"))+"\n")
		}, ""},
		"a Git folder whose commondir is outside": {func(t *testing.T, project, outside string) {
			put(t, filepath.Join(project, ".git", "HEAD"), "ref: refs/heads/none\n")
			put(t, filepath.Join(project, ".git", "commondir"), filepath.ToSlash(filepath.Join(outside, ".git"))+"\n")
		}, ""},
		"alternates outside": {func(t *testing.T, project, outside string) {
			gitTest(t, project, "init", "-q")
			put(t, filepath.Join(project, ".git", "objects", "info", "alternates"), filepath.ToSlash(filepath.Join(outside, ".git", "objects"))+"\n")
		}, ""},
		"alternates of alternates outside": {func(t *testing.T, project, outside string) {
			gitTest(t, project, "init", "-q")
			put(t, filepath.Join(project, ".git", "objects", "info", "alternates"), "../../second\n")
			put(t, filepath.Join(project, "second", "info", "alternates"), filepath.ToSlash(filepath.Join(outside, ".git", "objects"))+"\n")
		}, ""},
		"alternates inside": {func(t *testing.T, project, _ string) {
			commitRepository(t, project, "PROJECT")
			if err := os.Rename(filepath.Join(project, ".git", "objects"), filepath.Join(project, "second")); err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(project, ".git", "objects", "info", "alternates"), "../../second\n")
		}, "PROJECT"},
		"an objects folder that is a link outside": {func(t *testing.T, project, outside string) {
			gitTest(t, project, "init", "-q")
			if err := os.RemoveAll(filepath.Join(project, ".git", "objects")); err != nil {
				t.Fatal(err)
			}
			linkFolder(t, filepath.Join(outside, ".git", "objects"), filepath.Join(project, ".git", "objects"))
		}, ""},
		"a pack folder that is a link outside": {func(t *testing.T, project, outside string) {
			gitTest(t, outside, "repack", "-adq")
			gitTest(t, project, "init", "-q")
			if err := os.Remove(filepath.Join(project, ".git", "objects", "pack")); err != nil {
				t.Fatal(err)
			}
			linkFolder(t, filepath.Join(outside, ".git", "objects", "pack"), filepath.Join(project, ".git", "objects", "pack"))
		}, ""},
		"objects fetched from an outside repository": {func(t *testing.T, project, outside string) {
			gitTest(t, outside, "config", "uploadpack.allowAnySHA1InWant", "true")
			gitTest(t, outside, "config", "uploadpack.allowFilter", "true")
			gitTest(t, project, "init", "-q")
			for key, value := range map[string]string{"core.repositoryFormatVersion": "1", "extensions.partialClone": "o",
				"remote.o.url": filepath.ToSlash(outside), "remote.o.promisor": "true", "remote.o.partialclonefilter": "blob:none"} {
				gitTest(t, project, "config", key, value)
			}
		}, ""},
		"linked worktree of an outside repository": {func(t *testing.T, project, outside string) {
			gitTest(t, outside, "worktree", "add", "-q", "--detach", project)
		}, "OUTSIDE"},
		"a .git file that names another folder's worktree": {func(t *testing.T, project, outside string) {
			gitTest(t, outside, "worktree", "add", "-q", "--detach", filepath.Join(filepath.Dir(outside), "other"))
			put(t, filepath.Join(project, ".git"), "gitdir: "+filepath.ToSlash(filepath.Join(outside, ".git", "worktrees", "other"))+"\n")
		}, ""},
		"a forged worktree record": {func(t *testing.T, project, outside string) {
			record := filepath.Join(filepath.Dir(outside), "worktrees", "w")
			put(t, filepath.Join(record, "HEAD"), "ref: refs/heads/none\n")
			put(t, filepath.Join(record, "commondir"), filepath.ToSlash(filepath.Join(outside, ".git"))+"\n")
			put(t, filepath.Join(record, "gitdir"), filepath.ToSlash(filepath.Join(project, ".git"))+"\n")
			put(t, filepath.Join(project, ".git"), "gitdir: "+filepath.ToSlash(record)+"\n")
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			t.Setenv("HOME", filepath.Join(base, "home"))
			t.Setenv("USERPROFILE", filepath.Join(base, "home"))
			project, outside := filepath.Join(base, "project"), filepath.Join(base, "outside")
			commitRepository(t, outside, "OUTSIDE")
			if name != "linked worktree of an outside repository" {
				if err := os.Mkdir(project, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			c.prepare(t, project, outside)
			commit := headOf(t, outside)
			if c.served == "PROJECT" {
				commit = headOf(t, project)
			}
			data, err := publishCommit(t, tools.NewReadBoundary([]string{project}, nil, tools.CredentialSources{}), project, "", commit)
			if c.served != "" {
				if err != nil || data != c.served {
					t.Fatalf("published %q, %v, want %q", data, err, c.served)
				}
				return
			}
			if err == nil {
				t.Fatalf("published another repository's file: %q", data)
			}
			t.Log(err)
			if !strings.Contains(name, "fetched") { // that one is only a missing object
				assertProjectReadDenied(t, err)
			}
			if strings.Contains(name, "fetched") {
				// No mode fetches: the repository says where from, and with what.
				if data, err := publishCommit(t, nil, project, "", commit); err == nil {
					t.Fatalf("fetched %q", data)
				}
				return
			}
			// Full access is unchanged.
			if data, err := publishCommit(t, nil, project, "", commit); err != nil || data != "OUTSIDE" {
				t.Fatalf("with no boundary: %q, %v", data, err)
			}
		})
	}
}

// A repository in a folder the operator added is read there.
func TestProjectCommitPublishFromAnAddedFolder(t *testing.T) {
	base := t.TempDir()
	project, added := filepath.Join(base, "project"), filepath.Join(base, "added")
	commitRepository(t, project, "PROJECT")
	commitRepository(t, added, "ADDED")
	boundary := tools.NewReadBoundary([]string{project}, []toolperm.AddedFolder{{Path: added, RuleKey: "rule"}}, tools.CredentialSources{})
	if data, err := publishCommit(t, boundary, project, added, headOf(t, added)); err != nil || data != "ADDED" {
		t.Fatalf("published %q, %v", data, err)
	}
	_, err := publishCommit(t, tools.NewReadBoundary([]string{project}, nil, tools.CredentialSources{}), project, added, headOf(t, added))
	assertProjectReadDenied(t, err)
}

func headOf(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func publishCommit(t *testing.T, boundary *tools.ReadBoundary, project, repository, commit string) (string, error) {
	t.Helper()
	ctx := context.Background()
	if boundary != nil {
		ctx = tools.WithReadBoundary(ctx, boundary)
	}
	store := &Store{objects: objects.Store{Root: filepath.Join(t.TempDir(), "objects")}, sources: &keptSources{}}
	items, err := store.captureCommit(ctx, seam.RunArtifactCaller{}, project,
		seam.RunArtifactCommitInput{Repository: repository, Commit: commit, Paths: []string{"notes.txt"}})
	if err != nil {
		return "", err
	}
	data, err := store.objects.Read(ctx, items[0].ref)
	if err != nil {
		t.Fatal(err)
	}
	return string(data), nil
}
