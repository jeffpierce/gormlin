package config

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// configItemAlreadyRemovedMessage is the applied receipt's message for a
// remove whose item was already gone.
const configItemAlreadyRemovedMessage = "Already removed; nothing changed."

// applyMCPServerItem adds, edits or removes one server in the live list. Other
// servers are carried over exactly as saved, so a concurrent edit to another
// server is never undone by this one.
func applyMCPServerItem(current []seam.MCPServerConfig, item seam.MCPServerItemPatch) ([]seam.MCPServerConfig, error) {
	if item.Name == "" {
		return nil, invalidPolicy("An MCP server edit needs the server's name.")
	}
	index := mcpServerIndex(current, item.Name)
	out := cloneMCPServers(current)
	if out == nil {
		out = []seam.MCPServerConfig{}
	}
	switch item.Op {
	case seam.ConfigItemRemove:
		if item.Server != nil {
			return nil, invalidPolicy("Removing an MCP server takes only its name.")
		}
		if index < 0 {
			return out, nil
		}
		return append(out[:index], out[index+1:]...), nil
	case seam.ConfigItemAdd, seam.ConfigItemEdit:
	default:
		return nil, invalidPolicy(fmt.Sprintf("MCP server edit %q is not add, edit or remove.", item.Op))
	}
	if item.Server == nil {
		return nil, invalidPolicy(fmt.Sprintf("Saving MCP server %q needs its settings.", item.Name))
	}
	server := cloneMCPServers([]seam.MCPServerConfig{item.Server.MCPServerConfig})[0]
	if server.Name == "" {
		server.Name = item.Name
	}
	if item.Op == seam.ConfigItemEdit && index < 0 {
		return nil, configError(seam.CodeConfigItemMissing, "mcp_server_missing",
			fmt.Sprintf("No MCP server named %q is saved any more; it may have been removed. Add it again to keep it.", item.Name))
	}
	if err := validateMCPSandbox(server); err != nil {
		return nil, invalidPolicy(err.Error())
	}
	if other := mcpServerIndex(current, server.Name); other >= 0 && other != index {
		return nil, invalidPolicy(fmt.Sprintf("An MCP server named %q is already saved; edit that one instead.", server.Name))
	}
	if item.Op == seam.ConfigItemAdd {
		if index >= 0 {
			return nil, invalidPolicy(fmt.Sprintf("An MCP server named %q is already saved; edit that one instead.", item.Name))
		}
		if server.Name != item.Name {
			return nil, invalidPolicy("An added MCP server's name must match the name it is added under.")
		}
		if item.Server.PreserveURL {
			return nil, invalidPolicy(fmt.Sprintf("MCP server %q is new, so there is no saved URL to keep; enter its URL.", item.Name))
		}
		out = append(out, server)
	} else {
		previous := current[index]
		if item.Server.PreserveURL {
			server.URL = previous.URL
		}
		if server.Environment == nil {
			server.Environment = cloneStringMap(previous.Environment)
		}
		out[index] = server
	}
	if len(out) > mcpServerLimit {
		return nil, invalidPolicy(fmt.Sprintf("At most %d MCP servers can be saved.", mcpServerLimit))
	}
	if err := validateMCPServers(out); err != nil {
		return nil, invalidPolicy(err.Error())
	}
	return out, nil
}

func mcpServerIndex(servers []seam.MCPServerConfig, name string) int {
	for i := range servers {
		if servers[i].Name == name {
			return i
		}
	}
	return -1
}

func cloneMCPServerItem(item seam.MCPServerItemPatch) seam.MCPServerItemPatch {
	if item.Server != nil {
		server := *item.Server
		server.MCPServerConfig = cloneMCPServers([]seam.MCPServerConfig{item.Server.MCPServerConfig})[0]
		item.Server = &server
	}
	return item
}

// configItemChange names the item a per-item patch acts on, read against the
// live configuration the patch applies to; nil for any other patch.
func configItemChange(patch seam.ConfigPatch, live Config) *seam.ConfigItemChange {
	item := patch.MCPServer
	if item == nil {
		return nil
	}
	return &seam.ConfigItemChange{Kind: seam.ConfigItemMCPServer, Op: item.Op, ItemID: item.Name,
		AlreadyRemoved: item.Op == seam.ConfigItemRemove && item.Server == nil && item.Name != "" && mcpServerIndex(live.MCPServers, item.Name) < 0}
}

// alreadyRemovedOnly is a command whose only change removes an item already gone.
func alreadyRemovedOnly(cmd seam.ConfigApplyCommand, item *seam.ConfigItemChange) bool {
	return item != nil && item.AlreadyRemoved && cmd.FileInput == nil && cmd.Source != "" && configPatchCount(cmd.Patch) == 1
}

// patchErrorCode keeps the not-found code of a per-item edit; every other
// patch refusal is an invalid setting.
func patchErrorCode(err error) seam.Code {
	var typed seam.TypedError
	if errors.As(err, &typed) && (typed.Code == seam.CodeConfigItemMissing || typed.Code == seam.CodeConfigConflict) {
		return typed.Code
	}
	return seam.CodeConfigInvalid
}

// logConfigItem is the receipt line for a per-item patch, written once at
// commit with the revision it was applied to and the one it made.
func (a *Authority) logConfigItem(cmd seam.ConfigApplyCommand, r seam.ConfigApplyReceipt, commitErr error) {
	if r.Item == nil {
		return
	}
	outcome := r.Outcome
	if outcome == "applied" && r.Item.AlreadyRemoved {
		outcome = "already_removed"
	}
	if commitErr != nil {
		outcome = "commit_failed"
	}
	var after any
	if r.ResultingRevision != nil && commitErr == nil {
		after = *r.ResultingRevision
	}
	fields := []any{"module", "config", "receipt", true, "command_id", cmd.CommandID, "source", cmd.Source,
		"kind", string(r.Item.Kind), "op", string(r.Item.Op), "item_id", r.Item.ItemID,
		"revision_before", r.ObservedRevision, "revision_after", after, "outcome", outcome}
	if commitErr != nil {
		a.log.Error("configuration item patched", append(fields, "cause", commitErr.Error())...)
		return
	}
	if r.Outcome != "applied" {
		fields = append(fields, "error_code", r.ErrorCode, "cause", r.Message)
	}
	a.log.Info("configuration item patched", fields...)
}
