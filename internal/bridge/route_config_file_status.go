package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

// SchemaConfigFileStatus carries the outcome of the latest watched
// gormlin.json edit (applied, partly applied, rejected, unreadable) so the
// shell can tell the operator what happened without opening Admin.
const SchemaConfigFileStatus = "gormlin.config.file.status.v1"

func init() { schemaTable[KindEvent][SchemaConfigFileStatus] = struct{}{} }

// PostConfigFileStatus posts one status event with a fresh correlation id.
// The host composes the payload; it names keys and reasons, never values.
func (r *Router) PostConfigFileStatus(status any) error {
	corr := string(seam.NewOpaqueID())
	kind, payload := Outbound(KindEvent, SchemaConfigFileStatus, corr, status)
	return r.postState(kind, payload, corr)
}
