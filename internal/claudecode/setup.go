package claudecode

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
	toolsexec "github.com/jeffpierce/gormlin/internal/tools/exec"
)

// InstallPackage and InstallCommandLine are the single authoritative definition of
// what the install command runs. The page's consent screen shows this exact string
// and echoes it back as its consent; the bridge compares against this constant, so
// the screen, the request, the process, and the receipt cannot drift apart.
const (
	InstallPackage     = "@anthropic-ai/claude-code"
	InstallCommandLine = "npm install -g " + InstallPackage
)

// Bounds. The install is a network package install on someone's machine: minutes
// is normal, forever is not. The help read is a local process that either answers
// at once or is not going to.
const (
	InstallTimeout = 6 * time.Minute
	helpTimeout    = 20 * time.Second
	helpScanBytes  = 32 << 10
	helpScanLines  = 400
)

// State is the progress vocabulary both commands stream. It is a state word a
// surface renders as glyph+word, never a narration.
type State string

const (
	StateStarting State = "starting"
	StateRunning  State = "running"
	StateDone     State = "done"
	StateFailed   State = "failed"
	// StateLaunched is the sign-in terminal's only success: the process was
	// launched. It is not a claim that anyone signed in.
	StateLaunched State = "launched"
)

// ExecRunner is the existing exec tool machinery (internal/tools/exec). Setup
// depends on the interface so a test exercises the whole command with a fake
// process and nothing is installed or launched on this machine.
type ExecRunner interface {
	Run(ctx context.Context, p toolsexec.Params) (toolsexec.Result, error)
}

// Launcher opens a VISIBLE terminal window running executable with args and
// returns as soon as the window exists. It never captures the window's output:
// the user completes the sign-in in it, and a later discovery read is how the
// page learns the outcome.
type Launcher func(ctx context.Context, executable string, args []string) error

// Locator resolves one prerequisite program to the absolute path this host would
// launch. The production value is
// providerhost.ResolvePrerequisiteExecutable-backed, so this package and the
// discovery rows answer from the same fixed search.
type Locator func(kind seam.CredentialSourceKind) (string, bool)

// Setup is the host for both commands. Every field is written once at New.
type Setup struct {
	exec    ExecRunner
	launch  Launcher
	locate  Locator
	owner   seam.OpaqueID
	workdir string
	log     *slog.Logger
	now     func() time.Time
}

// Option adjusts one composed dependency. The defaults are the production ones.
type Option func(*Setup)

// WithLauncher replaces the visible-terminal launcher.
func WithLauncher(launcher Launcher) Option {
	return func(s *Setup) {
		if launcher != nil {
			s.launch = launcher
		}
	}
}

// WithLocator replaces the prerequisite-path resolver.
func WithLocator(locator Locator) Option {
	return func(s *Setup) {
		if locator != nil {
			s.locate = locator
		}
	}
}

// WithWorkdir sets the directory npm runs in. A global install does not depend on
// it, but the exec seam requires one rather than inventing a working directory.
func WithWorkdir(dir string) Option {
	return func(s *Setup) {
		if strings.TrimSpace(dir) != "" {
			s.workdir = dir
		}
	}
}

// WithClock replaces the clock, so a test can assert a duration.
func WithClock(now func() time.Time) Option {
	return func(s *Setup) {
		if now != nil {
			s.now = now
		}
	}
}

// New composes the setup host. runner is the exec tool; owner is the principal
// this host was composed for. A nil runner is a valid, unwired state: every
// command then refuses with dependency-unavailable rather than pretending.
func New(runner ExecRunner, owner seam.OpaqueID, log *slog.Logger, options ...Option) *Setup {
	if log == nil {
		log = slog.Default()
	}
	s := &Setup{exec: runner, owner: owner, log: log, now: time.Now,
		launch:  LaunchTerminal,
		workdir: defaultWorkdir(),
		locate: func(kind seam.CredentialSourceKind) (string, bool) {
			return providerhost.ResolvePrerequisiteExecutable(log, kind)
		},
	}
	for _, option := range options {
		if option != nil {
			option(s)
		}
	}
	return s
}

// Owner is the principal this host was composed for; the bridge stamps the
// request principal and a mismatch is refused rather than served.
func (s *Setup) Owner() seam.OpaqueID {
	if s == nil {
		return ""
	}
	return s.owner
}

// defaultWorkdir prefers the user's home directory and falls back to the OS temp
// directory, so an unusual environment still has one real, existing directory.
func defaultWorkdir() string {
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		return home
	}
	return os.TempDir()
}

// shellSafePath refuses a path this host will not hand to a command processor.
// The visible-terminal launch goes through cmd.exe, which re-parses its own
// command line, so a path carrying a shell metacharacter is refused rather than
// quoted-and-hoped. No path here ever came from a page; this is the second gate.
func shellSafePath(path string) bool {
	return strings.TrimSpace(path) == path && path != "" &&
		!strings.ContainsAny(path, "&|<>^\"'`\r\n\x00")
}

// renderCommandLine is the exact string a consent screen shows and a consent
// echoes. A path containing a space is quoted, so what the user reads is what the
// host runs.
func renderCommandLine(executable string, args ...string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, quoteArgument(executable))
	for _, arg := range args {
		parts = append(parts, quoteArgument(arg))
	}
	return strings.Join(parts, " ")
}

func quoteArgument(value string) string {
	if strings.ContainsAny(value, " \t") {
		return `"` + value + `"`
	}
	return value
}
