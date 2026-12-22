package hostgittest

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Route is one way a repository can name a program. Arm sets it up; Live is a
// plain git command that shows the program does run.
type Route struct {
	Name string
	Arm  func(r *Repo)
	Live []string
}

var hookNames = []string{"post-checkout", "post-merge", "pre-merge-commit", "commit-msg", "prepare-commit-msg", "reference-transaction", "post-index-change", "post-commit"}

// Routes are those that reach a command the host runs in a work tree. The
// repository then has a.txt changed without changing its length.
func Routes() []Route {
	status := []string{"status", "--porcelain"}
	setMonitor := func(r *Repo, file string) { r.Git("config", "--file", file, "core.fsmonitor", r.Script("fsmonitor")) }
	hooks := func(r *Repo, dir string) {
		for _, name := range hookNames {
			script := r.Script(name)
			raw, err := os.ReadFile(script)
			if err == nil {
				err = os.MkdirAll(dir, 0o755)
			}
			if err == nil {
				err = os.WriteFile(filepath.Join(dir, name), raw, 0o755)
			}
			if err != nil {
				r.t.Fatal(err)
			}
		}
	}
	filter := func(kind string) func(r *Repo) {
		return func(r *Repo) {
			r.Write(".git/info/attributes", "a.txt filter=named\n")
			r.Git("config", "filter.named."+kind, r.Program())
		}
	}
	checkout := []string{"checkout", "-f", "HEAD", "--", "a.txt"}
	return []Route{
		{"core.fsmonitor", func(r *Repo) { setMonitor(r, ".git/config") }, status},
		{"include.path", func(r *Repo) {
			setMonitor(r, ".git/extra")
			r.Git("config", "include.path", "extra")
		}, status},
		{"includeIf", func(r *Repo) {
			setMonitor(r, ".git/extra")
			r.Git("config", "includeIf.gitdir:**.path", "extra")
		}, status},
		{"config.worktree", func(r *Repo) {
			r.Git("config", "extensions.worktreeConfig", "true")
			setMonitor(r, ".git/config.worktree")
		}, status},
		{"filter clean in .git/info/attributes", filter("clean"), status},
		{"filter clean in .gitattributes", func(r *Repo) {
			r.Write(".gitattributes", "a.txt filter=named\n")
			r.Git("config", "filter.named.clean", r.Program())
		}, status},
		{"filter smudge", filter("smudge"), checkout},
		{"filter process", filter("process"), checkout},
		{".git/hooks", func(r *Repo) { hooks(r, filepath.Join(r.Dir, ".git", "hooks")) }, []string{"update-ref", "refs/heads/live", "HEAD"}},
		{"core.hooksPath", func(r *Repo) {
			hooks(r, filepath.Join(r.Dir, ".husky"))
			r.Git("config", "core.hooksPath", ".husky")
		}, []string{"update-ref", "refs/heads/live", "HEAD"}},
		{"a hook named in configuration", func(r *Repo) { // git 2.54 and later
			r.Git("config", "hook.named.command", r.Script("config-hook"))
			for _, event := range hookNames {
				r.Git("config", "--add", "hook.named.event", event)
			}
		}, []string{"update-ref", "refs/heads/live", "HEAD"}},
		{"a submodule's fsmonitor", func(r *Repo) { r.submodule("core.fsmonitor", r.Script("fsmonitor")) }, status},
		{"a submodule's filter", func(r *Repo) {
			r.submodule("filter.named.clean", r.Program())
			r.Write("sub/.gitattributes", "a.txt filter=named\n")
			r.Write("sub/a.txt", "two\n")
		}, status},
	}
}

func (r *Repo) submodule(key, value string) {
	r.t.Helper()
	r.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", "./", "sub")
	r.Commit("submodule")
	r.Git("-C", "sub", "config", key, value)
}

// FetchRoutes are those that run when git fetches an object the repository
// says a remote has.
func FetchRoutes() []Route {
	remote := func(url func(r *Repo) string, settings func(r *Repo) []string) func(r *Repo) {
		return func(r *Repo) {
			pairs := append([]string{"core.repositoryFormatVersion", "1", "extensions.partialClone", "origin", "remote.origin.promisor", "true",
				"remote.origin.partialclonefilter", "blob:none", "remote.origin.url", url(r)}, settings(r)...)
			for i := 0; i < len(pairs); i += 2 {
				r.Git(append(append([]string{"config"}, strings.Fields(pairs[i])...), pairs[i+1])...)
			}
		}
	}
	fixed := func(url string) func(*Repo) string { return func(*Repo) string { return url } }
	live := []string{"rev-parse", "--verify", MissingCommit + "^{commit}"}
	return []Route{
		{"core.sshCommand", remote(fixed("ssh://host.invalid/repo"), func(r *Repo) []string { return []string{"core.sshCommand", r.Script("ssh")} }), live},
		{"an ext transport", remote(func(r *Repo) string { return "ext::" + r.Script("ext") }, func(*Repo) []string { return []string{"protocol.ext.allow", "always"} }), live},
		{"credential.helper", remote(func(r *Repo) string {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("WWW-Authenticate", `Basic realm="scratch"`)
				w.WriteHeader(http.StatusUnauthorized)
			}))
			r.t.Cleanup(server.Close)
			return server.URL + "/repo"
		}, func(r *Repo) []string {
			return []string{"credential.helper", "", "--add credential.helper", "!" + r.Script("credential")}
		}), live},
	}
}

// MissingCommit is a commit no scratch repository has.
const MissingCommit = "1234567890123456789012345678901234567890"

// Arm sets a route up, shows with plain git that its program runs, and leaves
// a.txt changed.
func (r *Repo) Arm(route Route) {
	r.t.Helper()
	route.Arm(r)
	r.Write("a.txt", "two\n")
	out, _ := r.Try(route.Live...)
	if r.Ran() == "" {
		r.t.Skipf("this git does not run the program at all: %s", out)
	}
	r.Write("a.txt", "two\n")
}

// Textconv runs when git shows a commit's changes.
func Textconv() Route {
	return Route{"textconv", func(r *Repo) {
		r.Write(".git/info/attributes", "a.txt diff=named\n")
		r.Git("config", "diff.named.textconv", r.Script("textconv"))
	}, []string{"show", "HEAD"}}
}

// MergeRoutes are those that run when the host merges branch side, which
// changed a.txt when conflict is set and another file otherwise.
func MergeRoutes() []Route {
	side := func(r *Repo, file string) {
		r.Git("checkout", "-q", "-b", "side")
		r.Write(file, "side\n")
		r.Commit("side")
		r.Git("checkout", "-q", "main")
		r.Write("a.txt", "main\n")
		r.Commit("main")
	}
	return []Route{
		{"a merge driver", func(r *Repo) {
			side(r, "a.txt")
			r.Write(".git/info/attributes", "a.txt merge=named\n")
			r.Git("config", "merge.named.driver", r.Script("driver"))
		}, []string{"merge-tree", "--write-tree", "main", "side"}},
		{"gpg.program", func(r *Repo) {
			side(r, "b.txt")
			r.Git("config", "commit.gpgSign", "true")
			r.Git("config", "gpg.program", r.Script("gpg"))
		}, []string{"commit-tree", "-S", "-m", "x", "HEAD^{tree}"}},
		{"gc.recentObjectsHook", func(r *Repo) {
			r.Git("repack", "-dq")
			side(r, "b.txt")
			r.Git("repack", "-dq")
			for key, value := range map[string]string{"gc.auto": "1", "gc.autoPackLimit": "1", "gc.autoDetach": "false", "gc.cruftPacks": "false", "gc.pruneExpire": "1.second.ago", "gc.recentObjectsHook": r.Script("gc")} {
				r.Git("config", key, value)
			}
			// Something unreachable, so the program is asked about it.
			r.Git("commit-tree", "-m", "loose", "HEAD^{tree}")
			time.Sleep(2500 * time.Millisecond)
		}, []string{"prune", "--dry-run", "--expire=1.second.ago"}},
	}
}
