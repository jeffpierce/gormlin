package fileopen

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/defaultbrowser"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Editor is the program that opens a file for editing, as resolved when a
// file is opened. Source is "configured" for the editor set in Admin,
// "system_default" for the operating system's own handler, or "none".
type Editor struct {
	Executable string
	Arguments  []string
	Revision   uint64
	Source     string
}

// Opener carries out gormlin.file.open.v1 for the person's own click. Any
// existing regular file may be opened: there is no folder allow-list.
type Opener struct {
	editor func() Editor
	launch func(executable string, arguments []string, path string) (int, error)
	log    *slog.Logger
}

// NewOpener opens files with the editor the reader resolves at each open.
func NewOpener(editor func() Editor, log *slog.Logger) *Opener {
	if log == nil {
		log = slog.Default()
	}
	return &Opener{editor: editor, launch: Launch, log: log}
}

// OpenFile checks the path, then launches, reads or resolves the file as the
// mode asks. Every request leaves one INFO receipt naming the file, never its
// folder.
func (o *Opener) OpenFile(ctx context.Context, command seam.FileOpenCommand) seam.FileOpenReply {
	reply := seam.FileOpenReply{Mode: command.Mode, Name: filepath.Base(command.Path)}
	refuse := func(decision, message string, cause error) seam.FileOpenReply {
		reply.OK, reply.Message = false, message
		o.log.InfoContext(ctx, "local file open refused", "module", string(seam.ModuleShell), "receipt", true, "mode", string(command.Mode),
			"file", reply.Name, "line", command.Line, "decision", decision, "cause", cause)
		return reply
	}
	if command.Path == "" || !filepath.IsAbs(command.Path) {
		return refuse("not_absolute", "Only a full file path can be opened: "+reply.Name, nil)
	}
	path := filepath.Clean(command.Path)
	reply.Path, reply.Name = path, filepath.Base(path)
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return refuse("missing", "That file no longer exists: "+reply.Name, err)
	case err != nil:
		return refuse("unreadable", "That file could not be read: "+reply.Name, err)
	case info.IsDir():
		return refuse("directory", "That is a folder, not a file: "+reply.Name, nil)
	case !info.Mode().IsRegular():
		return refuse("not_regular", "That is not an ordinary file: "+reply.Name, nil)
	}
	attrs := []any{"module", string(seam.ModuleShell), "receipt", true, "mode", string(command.Mode), "file", reply.Name, "line", command.Line, "bytes", info.Size()}
	switch command.Mode {
	case seam.FileOpenEditor:
		editor := o.editor()
		pid, err := o.launch(editor.Executable, editor.Arguments, path)
		if err != nil {
			message := "Your editor could not be started for " + reply.Name + "."
			var refusal *Refusal
			if errors.As(err, &refusal) {
				message = refusal.Message
			}
			return refuse("launch_failed", message, err)
		}
		attrs = append(attrs, "opener", editor.Source, "executable", filepath.Base(editor.Executable), "config_revision", editor.Revision, "pid", pid)
	case seam.FileOpenBrowser:
		if !catalog.IsLocalBrowserFile(path) {
			return refuse("not_browser_file", "The Browser does not show this kind of file: "+reply.Name, nil)
		}
		reply.URL = defaultbrowser.FileURL(path)
	case seam.FileOpenDocument, seam.FileOpenImage:
		if decision, message, err := read(&reply, path, info.Size(), command.Mode); decision != "" {
			return refuse(decision, message, err)
		}
	default:
		return refuse("unknown_mode", "Gormlin does not know how to open that file.", nil)
	}
	reply.OK = true
	o.log.InfoContext(ctx, "local file opened", attrs...)
	return reply
}
