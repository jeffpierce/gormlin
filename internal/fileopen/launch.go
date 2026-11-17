// Package fileopen opens local files for the person: it launches the editor
// set in Admin (or the system's default app), and reads the documents and
// images the app shows itself. Review, run artifacts and chat links all open a
// file through Launch.
package fileopen

import (
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/procspawn"
)

// Refusal is a launch refused before any process started. Message is the
// sentence the person reads; Cause is what was observed.
type Refusal struct {
	Message string
	Cause   error
}

func (r *Refusal) Error() string { return r.Message }
func (r *Refusal) Unwrap() error { return r.Cause }

// Launch starts executable with arguments and the file path last, in the
// file's folder, and lets it run on its own. The executable must be an
// absolute path to a program file; there is no shell and no PATH search. A pid
// above zero with an error means the process started but was not released.
func Launch(executable string, arguments []string, path string) (int, error) {
	if !filepath.IsAbs(executable) {
		return 0, &Refusal{Message: "No editor was found. Set one in Admin to open files."}
	}
	info, err := os.Stat(executable)
	if err != nil {
		return 0, &Refusal{Message: "The editor program could not be found. Check the editor set in Admin.", Cause: err}
	}
	if !info.Mode().IsRegular() {
		return 0, &Refusal{Message: "The editor set in Admin is not a program file."}
	}
	process := procspawn.Command(executable, append(append([]string(nil), arguments...), path)...)
	process.Dir = filepath.Dir(path)
	if err := process.Start(); err != nil {
		return 0, err
	}
	pid := process.Process.Pid
	return pid, process.Process.Release()
}
