package main

import (
	"context"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
)

const popupTabTimeout = 20 * time.Second

// openPopupTab opens a page's noopener tab link as a Gormlin tab. The shim has
// already cancelled the popup on CEF's declared disposition and
// no_javascript_access; a background disposition leaves the opener active.
func (b *browserWiring) openPopupTab(ev cef.Event) {
	p := ev.Popup
	background := p.Disposition == cef.DispositionNewBackgroundTab
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "opener_handle", ev.Handle,
		"popup_id", p.PopupID, "disposition", cef.DispositionName(p.Disposition), "background", background,
		"target_url", shell.RedactNavigationURL(p.URL)}
	b.mu.Lock()
	opener := b.tabs[ev.Handle]
	stopping := b.shuttingDown
	if opener != nil {
		args = append(args, "opener_tab_id", opener.ID)
	}
	b.mu.Unlock()
	switch {
	case opener == nil:
		b.log.Warn("browser popup tab refused", append(args, "reason", "opener_not_a_tab")...)
		return
	case stopping || b.browserWindowTearingDown():
		b.log.Warn("browser popup tab refused", append(args, "reason", "browser_shutting_down")...)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), popupTabTimeout)
		defer cancel()
		tabID, err := b.createTabWith(ctx, p.URL, false,
			tabCreateOptions{cause: causePagePopupTab, background: background, pageOwner: true})
		if err != nil {
			b.log.Warn("browser popup tab failed", append(args, "error", err)...)
			return
		}
		b.log.Info("browser popup opened as tab", append(args, "tab_id", tabID)...)
	}()
}
