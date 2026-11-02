package bridge

import (
	"github.com/jeffpierce/gormlin/internal/hostwire"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// SchemaConfigFileStatus carries the outcome of the latest watched
// gormlin.json edit (applied, partly applied, rejected, unreadable) so the
// shell can tell the operator what happened without opening Admin.
const SchemaConfigFileStatus = hostwire.SchemaConfigFileStatus

func init() { schemaTable[KindEvent][SchemaConfigFileStatus] = struct{}{} }

// PostConfigFileStatus posts one status event with a fresh correlation id.
// The host composes the payload; it names keys and reasons, never values.
func (r *Router) PostConfigFileStatus(status hostwire.ConfigFileStatus) error {
	corr := string(seam.NewOpaqueID())
	kind, payload := OutboundWire(KindEvent, SchemaConfigFileStatus, corr, status)
	return r.postState(kind, payload, corr)
}
