package main

import (
	"log/slog"
	"path/filepath"
)

// editorCommand is the program and leading arguments that open a file for
// editing: the editor set in Admin, or with none set the operating system's
// own handler for the file, the way other desktop apps open a file. The
// executable is empty when neither exists. Source names which it is:
// "configured", "system_default" or "none". Review, run artifacts and local
// file links all open files through it.
func editorCommand(log *slog.Logger, executable string, arguments []string, revision uint64) (string, []string, string) {
	source := "configured"
	program, args := executable, append([]string(nil), arguments...)
	if program == "" {
		source = "system_default"
		program, args = systemFileOpener()
		if program == "" {
			source = "none"
		}
	}
	if log != nil {
		log.Debug("editor command resolved", "module", "review", "source", source, "executable", filepath.Base(program), "config_revision", revision)
	}
	return program, args, source
}
