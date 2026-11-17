package seam

import "context"

// Wire types for gormlin.file.open.v1: the window opening a local file someone
// clicked in chat or in a document the app shows. Gormlin shows what it can
// itself (contracts/catalog/local-file-kinds.v1.json); everything else opens
// in the editor set in Admin, or the system's default app.

const SchemaFileOpen = "gormlin.file.open.v1"

// FileOpenMode is what the window asks the host to do with the file.
type FileOpenMode string

const (
	// FileOpenEditor launches the editor set in Admin, or the system's default app.
	FileOpenEditor FileOpenMode = "editor"
	// FileOpenDocument returns a Markdown document's text for the document view.
	FileOpenDocument FileOpenMode = "document"
	// FileOpenBrowser returns the file: URL a Browser tab opens.
	FileOpenBrowser FileOpenMode = "browser"
	// FileOpenImage returns an image's bytes as a data: URL a document draws.
	FileOpenImage FileOpenMode = "image"
)

// FileOpenCommand names one local file by its full path. Line is the line a
// link pointed at, when it named one.
type FileOpenCommand struct {
	Path string       `json:"path"`
	Line int          `json:"line,omitempty"`
	Mode FileOpenMode `json:"mode"`
}

// FileOpenReply says whether the file was opened, read or resolved. Name is
// the file name and Path the cleaned full path. Text is a document's text, URL
// the file: or data: URL; TooLarge is set instead of either when the file is
// over the bound. Message says why not, in plain words.
type FileOpenReply struct {
	Mode     FileOpenMode `json:"mode"`
	OK       bool         `json:"ok"`
	Name     string       `json:"name"`
	Path     string       `json:"path,omitempty"`
	Text     string       `json:"text,omitempty"`
	URL      string       `json:"url,omitempty"`
	TooLarge bool         `json:"too_large,omitempty"`
	Message  string       `json:"message,omitempty"`
}

// FileOpener carries out one gormlin.file.open.v1 command.
type FileOpener interface {
	OpenFile(context.Context, FileOpenCommand) FileOpenReply
}
