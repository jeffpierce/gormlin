package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

const SchemaBrowserPageActivated = seam.SchemaBrowserPageActivated

func init() {
	schemaTable[KindEvent][SchemaBrowserPageActivated] = struct{}{}
}

// PostBrowserPageActivated tells the shell the operator clicked or focused the
// web page. A closed page is not an error (postState logs it).
func (r *Router) PostBrowserPageActivated(event seam.BrowserPageActivatedEvent) error {
	corr := string(seam.NewOpaqueID())
	kind, payload := OutboundWire(KindEvent, SchemaBrowserPageActivated, corr, event)
	return r.postState(kind, payload, corr)
}
