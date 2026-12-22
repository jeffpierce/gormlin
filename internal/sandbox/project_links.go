package sandbox

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Every system closes a protected place by its path. A file in it can have a
// second name (a hard link) elsewhere, made before the place was protected or
// by a program outside the sandbox, and stays open there. So a launch is
// refused when a protected file has a name a command could read.

// Each walk of one check, through the protected places or through what
// commands may read, has this limit. Tests lower it. The time is for a cold
// disk: a second reading of 50,000 files takes a third of a second on Windows,
// the first one five.
var maxLinkEntries, maxLinkTime = pathid.MaxLinkEntries, time.Minute

// searchedPrograms are the folders of programs already searched, each with
// what was looked for. Commands cannot write there, so once for each run of
// Gormlin is enough.
var searchedPrograms sync.Map

// Reach is what commands may read.
type Reach struct {
	Write    []string // folders they may also write
	Added    []string // folders the person added
	Programs []string // installed programs
	// SignIns are closed places among the programs. The system itself keeps
	// second names of such files there (Nix does), so for these only a name
	// in the project or an added folder counts.
	SignIns []string
}

// LinkRefusal says why a command was not started.
type LinkRefusal struct{ Cause, Path, Message string }

func (r *LinkRefusal) Error() string { return r.Message }

func (c *linkCheck) refuse(path, name string) error {
	kept, reach := c.wording(path)
	return &LinkRefusal{"protected_file_has_other_name", path, fmt.Sprintf("%s, but the same file has another name, \"%s\" (a hard link), where a command could %s it. Delete \"%s\", or make the protected file a separate one: copy it, delete the original and give the copy its name. Then try again, or use Full mode", kept, name, reach, name)}
}

// wording is what is done for the file at path, and what another name undoes.
func (c *linkCheck) wording(path string) (kept, reach string) {
	if c.writes {
		return fmt.Sprintf("One of your rules keeps \"%s\" from being written", path), "write"
	}
	return fmt.Sprintf("Project mode keeps \"%s\" closed", path), "read"
}

func refuseUnlisted(path string, err error) error {
	return &LinkRefusal{"protected_file_names_unproven", path, fmt.Sprintf("Gormlin could not look at \"%s\", so it cannot tell whether a protected file has another name (a hard link) that a command could read. Make it readable for your user, or use Full mode. Cause: %v", path, err)}
}

// ProgramFolders are the installed programs a Project command may read.
func ProgramFolders() []string {
	var out []string
	for _, mount := range projectRuntimeMounts() {
		out = append(out, mount.real)
	}
	return out
}

// RefuseOtherNames returns a LinkRefusal when a file in a protected place has
// a name a command could read, when one in noWrite has a name a command could
// write, or when that could not be ruled out.
func RefuseOtherNames(log *slog.Logger, denied []seam.ProjectDeniedPath, noWrite []string, reach Reach) error {
	c := &linkCheck{Reach: reach, own: slices.Concat(reach.Write, reach.Added), started: time.Now()}
	for _, deny := range denied {
		c.closed = append(c.closed, filepath.Clean(deny.Path))
	}
	if err := c.report(log); err != nil || len(noWrite) == 0 {
		return err
	}
	c = &linkCheck{Reach: Reach{Write: reach.Write}, own: reach.Write, closed: slices.Clone(noWrite), writes: true, started: time.Now()}
	return c.report(log)
}

func (c *linkCheck) report(log *slog.Logger) error {
	places := len(c.closed)
	err := c.run()
	fields := []any{"protected_places", places, "from_writing", c.writes, "entries", c.entries, "files_with_names_elsewhere", c.elsewhere,
		"unreadable", c.unlisted, "elapsed_ms", time.Since(c.started).Milliseconds()}
	var refusal *LinkRefusal
	switch {
	case errors.As(err, &refusal):
		log.Warn("Project launch refused: a protected file may be open under another name", append(fields, "cause_type", refusal.Cause, "path", refusal.Path, "cause", err.Error())...)
	case err == nil && (c.elsewhere > 0 || time.Since(c.started) > time.Second):
		log.Info("protected files have no other name a Project command can use", fields...)
	case err == nil:
		log.Debug("protected files have no other name a Project command can use", fields...)
	}
	return err
}

func (l launchSpec) refuseOtherNames(log *slog.Logger) error {
	reach := Reach{Write: l.writeRoots(), Added: l.project.added, SignIns: systemSignInPlaces(l.project.added)}
	for _, mount := range l.project.readOnly {
		if !slices.Contains(reach.Added, mount.real) {
			reach.Programs = append(reach.Programs, mount.real)
		}
	}
	return RefuseOtherNames(cmp.Or(log, slog.Default()).With("module", "sandbox", "receipt", true), l.project.protected, l.project.noWrite, reach)
}

type linkCheck struct {
	Reach
	own, closed                  []string
	writes                       bool // closed to writing only
	started                      time.Time
	entries, elsewhere, unlisted int
	mu                           sync.Mutex
}

func (c *linkCheck) walk() *pathid.LinkWalk {
	return &pathid.LinkWalk{MaxEntries: maxLinkEntries, MaxTime: maxLinkTime, Unreadable: func(path string, err error) error {
		// A command could itself have closed a folder in the project. What
		// lies elsewhere is closed to this user, and so to a command.
		if underAny(c.own, path) && !closedByOther(path) {
			return refuseUnlisted(path, err)
		}
		c.unlisted++
		return nil
	}}
}

// covered reports that path is in one of the closed places. A folder commands
// may write stays open inside one (ownFoldersBelow).
func (c *linkCheck) covered(places []string, path string) bool {
	return slices.ContainsFunc(places, func(place string) bool {
		return under(place, path) && !slices.ContainsFunc(c.Write, func(open string) bool { return under(place, open) && under(open, path) })
	})
}

func (c *linkCheck) isClosed(path string) bool {
	return c.covered(c.closed, path) || c.covered(c.SignIns, path)
}

func underAny(roots []string, path string) bool {
	return slices.ContainsFunc(roots, func(root string) bool { return under(root, path) })
}

// under is within for clean absolute paths, which are compared by the million.
func under(root, path string) bool {
	if root == "" || len(path) < len(root) {
		return false
	}
	if head := path[:len(root)]; head != root && (runtime.GOOS != "windows" || !strings.EqualFold(head, root)) {
		return false
	}
	return len(path) == len(root) || path[len(root)] == filepath.Separator || root[len(root)-1] == filepath.Separator
}
