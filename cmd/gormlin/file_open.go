package main

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/fileopen"
)

// localFileOpener opens the local files the person clicks in chat or in a
// document the app shows, with the same editor review and run artifacts use.
func localFileOpener(authority *config.Authority, log *slog.Logger) *fileopen.Opener {
	return fileopen.NewOpener(func() fileopen.Editor {
		snapshot := authority.Current()
		executable, arguments, source := editorCommand(log, snapshot.Config.EditorExecutable, snapshot.Config.EditorArguments, uint64(snapshot.Revision))
		return fileopen.Editor{Executable: executable, Arguments: arguments, Revision: uint64(snapshot.Revision), Source: source}
	}, log)
}
