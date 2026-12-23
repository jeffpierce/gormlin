package webmcp

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ActiveTab is the Browser's tab as the tab owner reports it. URL and Title are
// the tab owner's last native observation; the host never trusts a page for
// them.
type ActiveTab struct {
	Handle  int32
	TabID   string
	URL     string
	Title   string
	Private bool
}

type selectedTabKey struct{}

type selectedTab struct {
	handle int32
	check  func() error
}

// WithSelectedTab retains the candidate and its agent-access check from the
// caller's admission. A later tab selection cannot redirect the page read.
func WithSelectedTab(ctx context.Context, handle int32, check func() error) context.Context {
	return context.WithValue(ctx, selectedTabKey{}, selectedTab{handle: handle, check: check})
}

func (s *Service) selectedTab(ctx context.Context) (ActiveTab, bool) {
	if selection, ok := ctx.Value(selectedTabKey{}).(selectedTab); ok {
		return s.cfg.Tabs.Lookup(selection.handle)
	}
	return s.cfg.Tabs.Active()
}

func CheckSelectedTab(ctx context.Context) error {
	if selection, ok := ctx.Value(selectedTabKey{}).(selectedTab); ok && selection.check != nil {
		return selection.check()
	}
	return nil
}

type pageCheckKey struct{}

// WithPageCheck has check decide the page an action uses, named by the address
// its registry entry was made for, before its tools are returned or run. The
// tab owner's page can be another one by then: a released entry is cleared
// from a queue.
func WithPageCheck(ctx context.Context, check func(frameURL string) error) context.Context {
	return context.WithValue(ctx, pageCheckKey{}, check)
}

// checkPage can ask the operator and reads the disk. Never call it under s.mu.
func checkPage(ctx context.Context, frameURL string) error {
	if check, ok := ctx.Value(pageCheckKey{}).(func(string) error); ok && check != nil {
		return check(frameURL)
	}
	return nil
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

// Palace is the Palace owner's memory and catalog faces.
type Palace interface {
	seam.PalaceMemoryService
	seam.PalaceDatabaseCreator
}
