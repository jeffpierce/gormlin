package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/browser/extensions"
	"github.com/jeffpierce/gormlin/internal/folderpicker"
)

// composeBrowserExtensions builds the extension authority on the browser's CEF
// host and hands it, with the folder chooser, to the bridge. It runs after the
// browser started and before the bridge attaches, which subscribes to the
// authority's change push. Without a CEF host (engine missing) the fields stay
// unset and the extension routes refuse as not connected.
func (w *windowStartup) composeBrowserExtensions(d windowDeps, browser *browserWiring, deps *bridge.Deps) {
	if browser.adapter == nil {
		return
	}
	authority, err := extensions.New(w.ctx, extensions.Config{
		Control:  browser.adapter.host,
		DataRoot: d.cfg.DataRoot,
		OpenTab: func(ctx context.Context, url string) error {
			_, err := browser.createTab(ctx, url, false)
			return err
		},
		Log: w.log,
	})
	if err != nil {
		w.log.Error("browser extensions not composed", "module", "browser", "stage", "browser-extensions", "cause", err.Error())
		return
	}
	deps.BrowserExtensions = authority
	deps.BrowserExtensionFolderPick = func(ctx context.Context) (string, bool, error) {
		return folderpicker.Choose(ctx, w.sh.HWND(), "")
	}
}
