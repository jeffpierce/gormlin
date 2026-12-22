package hostgit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// inertSettings are the repository settings the host's git is given, as
// section.name or section.*.name. Each only changes how git reads or records
// content; none names a program, a file to read, or a place to write. Anything
// else in the repository's configuration is left out, so a setting this list
// does not know is ignored rather than obeyed.
var inertSettings = settingSet(`
core.repositoryformatversion core.bare core.filemode core.symlinks core.ignorecase core.precomposeunicode
core.autocrlf core.eol core.safecrlf core.logallrefupdates core.sparsecheckout core.sparsecheckoutcone
core.abbrev core.bigfilethreshold core.checkstat core.trustctime core.quotepath core.longpaths core.compression
core.loosecompression core.untrackedcache core.splitindex core.commitgraph core.multipackindex core.preloadindex
core.fscache core.hidedotfiles core.warnambiguousrefs core.checkroundtripencoding
extensions.objectformat extensions.compatobjectformat extensions.refstorage extensions.relativeworktrees
extensions.noop extensions.noop-v1 extensions.preciousobjects
user.name user.email user.useconfigonly author.name author.email committer.name committer.email
i18n.commitencoding i18n.logoutputencoding index.version index.sparse index.threads index.skiphash feature.manyfiles
merge.conflictstyle merge.renames merge.renamelimit merge.directoryrenames merge.renormalize
diff.renames diff.renamelimit diff.algorithm diff.indentheuristic
remote.*.url remote.*.pushurl remote.*.fetch remote.*.tagopt remote.*.prune remote.*.lfsurl remote.*.gh-resolved
branch.*.remote branch.*.merge branch.*.rebase branch.*.description branch.*.gh-merge-base branch.*.vscode-merge-base
lfs.repositoryformatversion lfs.url lfs.pushurl lfs.*.access lfs.*.locksverify lfs.locksverify
lfs.fetchinclude lfs.fetchexclude lfs.skipdownloaderrors lfs.concurrenttransfers`)

func settingSet(names string) map[string]bool {
	out := map[string]bool{}
	for _, name := range strings.Fields(names) {
		out[name] = true
	}
	return out
}

// setting is one configuration entry as git reports it: section and name in
// lower case, the part between them as written.
type setting struct {
	section, sub, name, value string
	hasSub, hasValue          bool
}

func (s setting) key() string {
	if s.hasSub {
		return s.section + "." + s.sub + "." + s.name
	}
	return s.section + "." + s.name
}

func (s setting) pattern() string {
	if s.hasSub {
		return s.section + ".*." + s.name
	}
	return s.section + "." + s.name
}

// repositoryConfig is what became of one repository's own configuration.
type repositoryConfig struct {
	kept    []setting
	dropped []string  // keys left out, never their values
	filters []string  // content filters it defines
	blocked []string  // of those, the ones the user's own configuration does not define
	partial bool      // a partial clone: git would fetch missing objects itself
	own     []setting // this checkout's own configuration file, for a worktree made from it
}

// configError is a repository configuration git cannot read.
type configError struct {
	stderr string
	cause  error
}

func (e *configError) Error() string { return "read the repository's configuration: " + e.stderr }
func (e *configError) Unwrap() error { return e.cause }

const maxConfigBytes = 4 << 20

// readConfig reads the repository's configuration once, and that checkout's
// own when it has one. Included files are not followed.
func readConfig(ctx context.Context, repository Repository, scratch string) (repositoryConfig, error) {
	var out repositoryConfig
	shared, err := readSettings(ctx, filepath.Join(repository.CommonDir, "config"), scratch)
	if err != nil {
		return out, err
	}
	perWorktree := false
	for _, s := range shared {
		if s.key() == "extensions.worktreeconfig" {
			perWorktree = !s.hasValue || slices.Contains([]string{"true", "yes", "on", "1"}, strings.ToLower(s.value))
		}
	}
	if perWorktree {
		own, err := readSettings(ctx, filepath.Join(repository.GitDir, "config.worktree"), scratch)
		if err != nil {
			return out, err
		}
		out.own = slices.DeleteFunc(slices.Clone(own), func(s setting) bool { return s.key() == "core.bare" || s.key() == "core.worktree" })
		shared = slices.Concat(shared, own)
	}
	for _, s := range shared {
		switch key := s.key(); {
		case inertSettings[s.pattern()]:
			if key != "core.bare" || repository.WorkTree != "" {
				out.kept = append(out.kept, s)
			}
			continue
		case key == "extensions.worktreeconfig":
			continue // both files were read above
		case s.section == "filter" && s.hasSub:
			if !slices.Contains(out.filters, s.sub) {
				out.filters = append(out.filters, s.sub)
			}
		case key == "extensions.partialclone", s.section == "remote" && s.name == "promisor":
			out.partial = true
		case s.section == "extensions":
			// Git refuses a repository whose format it does not know; so does the host.
			return out, fmt.Errorf("the repository uses the format extension %q, which Gormlin does not know", s.name)
		}
		if key := s.key(); !slices.Contains(out.dropped, key) {
			out.dropped = append(out.dropped, key)
		}
	}
	if repository.WorkTree == "" {
		out.kept = append(out.kept, setting{section: "core", name: "bare", value: "true", hasValue: true})
	}
	return out, nil
}

var parsed = struct {
	sync.Mutex
	files map[[sha256.Size]byte][]setting
}{files: map[[sha256.Size]byte][]setting{}}

// readSettings has git parse a private copy of one configuration file. What a
// file with the same bytes parsed to is remembered.
func readSettings(ctx context.Context, path, scratch string) ([]setting, error) {
	raw, err := readRegular(path, maxConfigBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the repository's configuration: %w", err)
	}
	digest := sha256.Sum256(raw)
	parsed.Lock()
	settings, known := parsed.files[digest]
	parsed.Unlock()
	if known {
		return settings, nil
	}
	private := filepath.Join(scratch, "repository-config")
	if err := os.WriteFile(private, raw, 0o600); err != nil {
		return nil, err
	}
	// GIT_DIR names nothing, so this git reads no repository.
	result, err := start(ctx, Request{}, []string{"-C", scratch, "config", "--file", private, "--no-includes", "--null", "--list"},
		[]string{"GIT_DIR=" + filepath.Join(scratch, "none")})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		stderr := strings.NewReplacer(private, path, filepath.ToSlash(private), path).Replace(result.Stderr)
		return nil, &configError{stderr: stderr, cause: err}
	}
	for entry := range bytes.SplitSeq(result.Stdout, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		key, value, hasValue := strings.Cut(string(entry), "\n")
		first, last := strings.Index(key, "."), strings.LastIndex(key, ".")
		if first < 0 {
			continue
		}
		s := setting{section: key[:first], name: key[last+1:], value: value, hasValue: hasValue}
		if last > first {
			s.sub, s.hasSub = key[first+1:last], true
		}
		settings = append(settings, s)
	}
	parsed.Lock()
	if len(parsed.files) >= 256 {
		clear(parsed.files)
	}
	parsed.files[digest] = settings
	parsed.Unlock()
	return settings, nil
}

var (
	quoteSub   = strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	quoteValue = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`, "\b", `\b`)
)

// configText writes settings as a git configuration file.
func configText(settings []setting) string {
	var out strings.Builder
	for _, s := range settings {
		if s.hasSub {
			fmt.Fprintf(&out, "[%s \"%s\"]\n", s.section, quoteSub.Replace(s.sub))
		} else {
			fmt.Fprintf(&out, "[%s]\n", s.section)
		}
		if s.hasValue {
			fmt.Fprintf(&out, "\t%s = \"%s\"\n", s.name, quoteValue.Replace(s.value))
		} else {
			fmt.Fprintf(&out, "\t%s\n", s.name)
		}
	}
	return out.String()
}

func (c repositoryConfig) filterAdvice(repository Repository) string {
	names := strings.Join(c.blocked, ", ")
	return fmt.Sprintf("Gormlin does not run programs a repository's own .git/config names, and %s needs its content filter there (%s) for this. "+
		"If you trust the filter, define it in your own Git configuration instead: `git lfs install` for Git LFS, otherwise `git config --global filter.%s.clean <command>` and the same for smudge or process.",
		repository.CommonDir, names, c.blocked[0])
}

// advice explains a failure caused by what the host left out, or is empty.
func (c repositoryConfig) advice(repository Repository, stderr string, code int) string {
	for _, name := range c.blocked {
		if strings.Contains(stderr, "filter") && strings.Contains(stderr, name) {
			return c.filterAdvice(repository)
		}
	}
	if c.partial && code == 128 { // git's own fatal error, not an answer such as "not an ancestor"
		return fmt.Sprintf("%s is a partial clone, and Gormlin does not fetch missing objects itself. If objects are missing, get them with your own Git first: `git fetch --refetch --no-filter`.", repository.CommonDir)
	}
	return ""
}
