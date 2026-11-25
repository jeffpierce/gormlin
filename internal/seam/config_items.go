package seam

// Per-item settings edits (Jeff's ruling, gormlin:189 'B: per-item patches').
// A list-shaped setting is changed one item at a time against the LIVE
// settings: there is no whole-list value and no revision the caller must
// match, so two edits made at once both land unless they name the same item.

// ConfigItemOp is what a per-item edit does to its one item.
type ConfigItemOp string

const (
	// ConfigItemAdd saves a new item; an item with the same key already saved
	// is refused in plain words (the add would overwrite it).
	ConfigItemAdd ConfigItemOp = "add"
	// ConfigItemEdit replaces the saved item with that key; an item that no
	// longer exists is refused with CodeConfigItemMissing.
	ConfigItemEdit ConfigItemOp = "edit"
	// ConfigItemRemove deletes the item; one already gone is a success.
	ConfigItemRemove ConfigItemOp = "remove"
)

// ConfigItemKind names the list a per-item edit changes, in receipts and logs.
type ConfigItemKind string

const (
	ConfigItemMCPServer ConfigItemKind = "mcp_server"
	ConfigItemRoutePool ConfigItemKind = "route_pool"
	ConfigItemSchedule  ConfigItemKind = "schedule"
)

// CodeConfigItemMissing is an edit of a saved item (MCP server, route pool or
// schedule) that no longer exists, usually because it was removed meanwhile.
const CodeConfigItemMissing Code = "ERR-CONFIG-ITEM-MISSING"

// MCPServerItemPatch adds, edits or removes ONE saved MCP server.
// Name is the item key: the saved server's name (for add, the new server's
// name). Server is the whole new value of that one server for add and edit;
// an edit whose Server.Name differs renames it. Remove sends no Server.
// Omitted Server.Environment keeps the saved literal values (see MCPServerView).
type MCPServerItemPatch struct {
	Op     ConfigItemOp    `json:"op"`
	Name   string          `json:"name"`
	Server *MCPServerPatch `json:"server,omitempty"`
}

// ConfigItemChange is the receipt's record of the one item a per-item edit
// acted on.
type ConfigItemChange struct {
	Kind   ConfigItemKind `json:"kind"`
	Op     ConfigItemOp   `json:"op"`
	ItemID string         `json:"item_id"`
	// AlreadyRemoved: a remove found the item already gone. The receipt is
	// applied, nothing changed, and no new revision was made.
	AlreadyRemoved bool `json:"already_removed,omitempty"`
}
