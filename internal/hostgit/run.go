// Package hostgit runs every git command the Gormlin host itself starts.
//
// A Project-mode command may write the project's .git, because git commit needs
// that, and the host then runs git in the same repository with no sandbox. Git
// starts programs its configuration names (filters, fsmonitor, textconv, hooks,
// merge drivers, credential helpers and more, a list that grows with each Git
// release), so the host never lets git read a repository's own configuration.
//
// Git takes that configuration from <GIT_COMMON_DIR>/config. Run gives git a
// private folder as GIT_COMMON_DIR: its config file holds only the repository
// settings known to name no program (config.go), copied from one read, and its
// other entries lead to the repository's real refs, logs and worktree records
// (shadow.go). A setting nobody here has heard of is left out, and a program
// rewriting .git/config while git runs changes nothing. The user's global and
// system configuration still applies. The command table below says what each
// git command needs beyond that; a command that is not in it is refused.
package hostgit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/procspawn"
)

// ErrOutputLimit is a command whose output passed Request.Limit; what came
// before it is not returned as if it were complete.
var ErrOutputLimit = errors.New("git output exceeds bound")

// Request is one git command.
type Request struct {
	Dir   string   // where git starts, as with git -C
	Args  []string // global options, the command, its arguments
	Env   []string // GIT_* entries win over discovery: GIT_DIR and the rest bind a repository already checked
	Stdin []byte
	Limit int // bytes of stdout allowed; 0 is no limit
	// Output receives stdout as git writes it; Result.Stdout is then empty.
	Output io.Writer
	Log    *slog.Logger // nil uses the default logger
	// NewWorktree is the folder a `worktree add` creates, so that its .git file
	// is made to name the repository and not the private folder.
	NewWorktree string
}

// Result is what git printed. Stderr is trimmed, and starts with what to do
// when the command failed for want of a setting the host left out.
type Result struct {
	Stdout []byte
	Stderr string
}

// command is what one git command needs from Run besides the private folder.
type command struct {
	// workTree: it compares working files, and would run git again inside each
	// submodule, with that submodule's own configuration.
	workTree bool
	// records: it writes worktree records, whose folder must exist to be led to.
	records bool
}

// commands is every git command the host may run. Before adding one, read what
// it starts by itself: a child git in a submodule reads that submodule's
// configuration, which the private folder does not cover.
var commands = map[string]command{
	"cat-file": {}, "check-ignore": {}, "commit-tree": {}, "config": {}, "diff": {workTree: true}, "diff-tree": {},
	"for-each-ref": {}, "hash-object": {}, "ls-files": {}, "ls-tree": {}, "merge": {}, "merge-base": {},
	"merge-tree": {}, "read-tree": {}, "reflog": {}, "rev-list": {}, "rev-parse": {}, "show": {}, "status": {workTree: true},
	"symbolic-ref": {}, "update-index": {}, "update-ref": {}, "worktree": {records: true}, "write-tree": {},
}

// fixed settings hold in every command and in every git it starts: no hooks,
// no file-watching program, no work inside submodules, and no background
// repacking, which would start further programs. Nothing asks the person
// anything: no signing, which can open a passphrase window, and no sign-in.
func fixedSettings(noHooks string) []string {
	return []string{"-c", "core.hooksPath=" + noHooks, "-c", "core.fsmonitor=false", "-c", "submodule.recurse=false",
		"-c", "gc.auto=0", "-c", "maintenance.auto=false", "-c", "commit.gpgSign=false", "-c", "credential.interactive=false"}
}

// Run runs one git command. A failure of git itself wraps *exec.ExitError.
func Run(ctx context.Context, request Request) (Result, error) {
	at := verbIndex(request.Args)
	if at < 0 {
		return Result{}, errors.New("hostgit: no git command given")
	}
	verb := request.Args[at]
	needs, known := commands[verb]
	if !known {
		return Result{}, fmt.Errorf("hostgit: git %s is not in the table of commands the host may run", verb)
	}
	if slices.Contains(request.Args, "--git-common-dir") {
		return Result{}, errors.New("hostgit: git would name the private folder; use Locate")
	}
	args := slices.Clone(request.Args)
	noIndex := verb == "diff" && slices.Contains(args, "--no-index")
	if needs.workTree && !noIndex {
		args = slices.Insert(args, at+1, "--ignore-submodules=dirty")
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	var repository Repository
	if !noIndex {
		var err error
		if repository, err = bound(request); err != nil {
			if verb == "rev-parse" && slices.Equal(request.Args[at:], []string{"rev-parse", "--show-toplevel"}) {
				// There is no repository, or a broken one. Git says which in its
				// own words; this command starts nothing, whatever it finds.
				return start(ctx, request, append([]string{"-C", request.Dir}, args...), nil)
			}
			return Result{}, fmt.Errorf("hostgit: git %s: %w", verb, err)
		}
	}
	shadow, err := newShadow(ctx, request, repository, needs)
	if err != nil {
		var refused *configError
		if errors.As(err, &refused) {
			return Result{Stderr: refused.stderr}, refused.cause
		}
		return Result{}, fmt.Errorf("hostgit: git %s: %w", verb, err)
	}
	defer shadow.close()
	if verb == "merge" && len(shadow.config.blocked) > 0 && !slices.Contains(args, "--abort") {
		// Refused whole: git would stop at the first such file, part way through.
		return Result{}, errors.New(shadow.config.filterAdvice(repository))
	}
	result, err := start(ctx, request, slices.Concat([]string{"-C", request.Dir}, fixedSettings(filepath.Join(shadow.dir, "no-hooks")), args), shadow.env)
	if request.NewWorktree != "" {
		if linkErr := shadow.nameRepository(request.NewWorktree); linkErr != nil && err == nil {
			err = linkErr
		}
	}
	if err != nil {
		if advice := shadow.config.advice(repository, result.Stderr, ExitCode(err)); advice != "" {
			result.Stderr = advice + "\n" + result.Stderr
		}
	}
	return result, err
}

// start runs git with only the environment given here: no GIT_* variable is
// inherited except the three that say where the user's own configuration is.
func start(ctx context.Context, request Request, args, env []string) (Result, error) {
	cmd := procspawn.CommandContext(ctx, "git", args...)
	ownTree(cmd)
	cmd.WaitDelay = 5 * time.Second // a child that kept git's output open cannot hold the host
	cmd.Env = environment(request.Env, env)
	if request.Stdin != nil {
		cmd.Stdin = bytes.NewReader(request.Stdin)
	}
	out, stderr := &bounded{limit: request.Limit}, &bounded{limit: 64 << 10, truncate: true}
	cmd.Stdout, cmd.Stderr = out, stderr
	if request.Output != nil {
		cmd.Stdout = request.Output
	}
	err := cmd.Run()
	if out.exceeded {
		return Result{}, ErrOutputLimit
	}
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	return Result{Stdout: out.Bytes(), Stderr: strings.TrimSpace(stderr.String())}, err
}

func environment(layers ...[]string) []string {
	var out []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		switch name = strings.ToUpper(name); name {
		case "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM":
		default:
			if strings.HasPrefix(name, "GIT_") {
				continue
			}
		}
		out = append(out, entry)
	}
	// A missing object fails at once instead of being fetched, and a program of
	// the user's own that needs a sign-in, such as Git LFS, gets none: an empty
	// GIT_ASKPASS keeps git from trying the other password programs.
	layers = append(layers, []string{"GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=none", "GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=", "SSH_ASKPASS_REQUIRE=never", "GCM_INTERACTIVE=never"})
	for _, layer := range layers {
		for _, entry := range layer {
			name, _, _ := strings.Cut(entry, "=")
			out = slices.DeleteFunc(out, func(have string) bool {
				other, _, _ := strings.Cut(have, "=")
				return other == name || runtime.GOOS == "windows" && strings.EqualFold(other, name)
			})
			out = append(out, entry)
		}
	}
	return out
}

// verbIndex is where the git command is, after git's own global options.
func verbIndex(args []string) int {
	for i := 0; i < len(args); i++ {
		if args[i] == "-c" {
			i++
		} else if !strings.HasPrefix(args[i], "-") {
			return i
		}
	}
	return -1
}

// ExitCode is git's exit status: 0 for no error, -1 when it did not exit.
func ExitCode(err error) int {
	var exit *exec.ExitError
	if err == nil {
		return 0
	}
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}

type bounded struct {
	bytes.Buffer
	limit              int
	truncate, exceeded bool
}

func (b *bounded) Write(p []byte) (int, error) {
	room := b.limit - b.Len()
	if b.limit == 0 || len(p) <= room {
		return b.Buffer.Write(p)
	}
	if b.truncate {
		b.Buffer.Write(p[:room])
		return len(p), nil
	}
	b.exceeded = true
	return 0, ErrOutputLimit
}
