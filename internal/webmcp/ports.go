package webmcp

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

// ActiveTab is the Browser's tab as the tab owner reports it. URL and Title are
// the tab owner's last native observation; the host never trusts a page for
// them.
type ActiveTab struct {
	Handle int32
	TabID  string
	URL    string
	Title  string
}

// Tabs is the tab owner's view. Active is false when the Browser has no active
// tab. Lookup finds a tab by cef handle, false once it is closed.
type Tabs interface {
	Active() (ActiveTab, bool)
	Lookup(handle int32) (ActiveTab, bool)
}

// Settings is settings.json under the data root (*settingsfile.File). Read is
// the effective view with gormlin.json laid over it; ReadStored and
// ReadOverride are its two layers; Write replaces a section of settings.json.
type Settings interface {
	Read(section string, v any) (bool, error)
	ReadStored(section string, v any) (bool, error)
	ReadOverride(section string, v any) (bool, error)
	Write(section string, v any) error
}

// Usage is the usage home's append-only log (*usagelog.Log).
type Usage interface {
	Append(usagelog.Line) error
}

// Palace is the Palace owner's memory and catalog faces.
type Palace interface {
	seam.PalaceMemoryService
	seam.PalaceDatabaseCreator
}
