package config

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func editMCP(name string, server seam.MCPServerPatch) seam.MCPServerItemPatch {
	return seam.MCPServerItemPatch{Op: seam.ConfigItemEdit, Name: name, Server: &server}
}

// gormlin:189: a per-item MCP edit applies to the live list. Remove of a
// server already gone is applied with no new revision; edit of one that is
// gone is refused with the not-found code; an add next to a server saved
// meanwhile keeps that server.
func TestMCPServerItemPatchAppliesToTheLiveList(t *testing.T) {
	a := NewAuthority(Defaults(), nil)
	live := Snapshot{Config: Defaults(), Revision: 7}
	live.Config.MCPServers = []seam.MCPServerConfig{{Name: "saved-meanwhile", Transport: "stdio", Command: "node"}}
	prepare := func(item seam.MCPServerItemPatch) seam.ConfigApplyReceipt {
		t.Helper()
		p, err := a.prepareControlSnapshot(seam.ConfigApplyCommand{CommandID: "c", Source: "test", Patch: seam.ConfigPatch{MCPServer: &item}}, live)
		if err != nil {
			t.Fatalf("prepare %s %s: %v", item.Op, item.Name, err)
		}
		if next, ok := p.Snapshot(); ok && item.Op == seam.ConfigItemAdd {
			if len(next.Config.MCPServers) != 2 || next.Config.MCPServers[0].Name != "saved-meanwhile" || next.Revision != 8 {
				t.Fatalf("add did not keep the server saved meanwhile: %+v rev %d", next.Config.MCPServers, next.Revision)
			}
		}
		return p.Receipt()
	}
	server := seam.MCPServerPatch{MCPServerConfig: seam.MCPServerConfig{Name: "new", Transport: "stdio", Command: "node"}}
	if r := prepare(seam.MCPServerItemPatch{Op: seam.ConfigItemAdd, Name: "new", Server: &server}); r.Outcome != "applied" || r.Item == nil || r.Item.Kind != seam.ConfigItemMCPServer {
		t.Fatalf("add receipt = %+v", r)
	}
	r := prepare(seam.MCPServerItemPatch{Op: seam.ConfigItemRemove, Name: "gone"})
	if r.Outcome != "applied" || r.ResultingRevision == nil || *r.ResultingRevision != 7 || r.Item == nil || !r.Item.AlreadyRemoved {
		t.Fatalf("remove of a missing server = %+v, want applied at the same revision", r)
	}
	if r := prepare(editMCP("gone", server)); r.Outcome != "rejected" || r.ErrorCode != seam.CodeConfigItemMissing {
		t.Fatalf("edit of a missing server = %+v, want %s", r, seam.CodeConfigItemMissing)
	}
	if r := prepare(seam.MCPServerItemPatch{Op: seam.ConfigItemAdd, Name: "saved-meanwhile", Server: &seam.MCPServerPatch{MCPServerConfig: seam.MCPServerConfig{Transport: "stdio", Command: "x"}}}); r.Outcome != "rejected" || r.ErrorCode != seam.CodeConfigInvalid {
		t.Fatalf("add over a saved name = %+v, want rejected", r)
	}
}
