package bridge

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

type browserExtensionsEvent struct {
	Extensions []seam.BrowserExtension `json:"extensions"`
}

// subscribeBrowserExtensions makes the host-lifetime push subscription. It runs
// once per router, when its normal deps are set (Publish, or Attach in tests).
func (r *Router) subscribeBrowserExtensions(deps Deps) {
	if deps.BrowserExtensions != nil {
		deps.BrowserExtensions.SubscribeExtensions(r.pushBrowserExtensions)
	}
}

// pushBrowserExtensions sends the full list to the page as an event. Chrome
// reports changes from any source (the panel, chrome://extensions, a crash), so
// the page replaces its list with each push instead of patching it.
func (r *Router) pushBrowserExtensions(list []seam.BrowserExtension) {
	if list == nil {
		list = []seam.BrowserExtension{}
	}
	corr := string(seam.NewOpaqueID())
	kind, payload := Outbound(KindEvent, SchemaBrowserExtensions, corr, browserExtensionsEvent{Extensions: list})
	r.log.Info("bridge: browser extensions pushed", "module", string(seam.ModuleBridge),
		"schema", SchemaBrowserExtensions, "correlation_id", corr, "count", len(list))
	r.post(kind, payload, corr)
}
