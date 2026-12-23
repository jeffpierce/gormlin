package config

import (
	"reflect"
	"slices"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An Always allow lands on the rules as they are when it is saved: a save that
// came between its preparation and its commit is kept, and one that denies the
// call refuses it.
func TestAlwaysAllowIsJudgedOnTheRulesItIsSavedOver(t *testing.T) {
	rule := func(scope string, level seam.PermissionLevel) seam.PermissionRule {
		return seam.PermissionRule{Subject: "fs.move", Agent: "*", Scope: scope, Level: level}
	}
	ask, allow := rule("mcp_server:a", seam.PermissionAsk), rule("mcp_server:a", seam.PermissionAlwaysAllow)
	for _, test := range []struct {
		between  seam.PermissionRule
		rejected bool
	}{{rule("mcp_server:b", seam.PermissionDeny), false}, {rule("mcp_server:a", seam.PermissionDeny), true}} {
		a := NewAuthority(Defaults(), nil)
		live := Snapshot{Config: Defaults(), Revision: 7}
		live.Config.Security.Permissions = []seam.PermissionRule{ask}
		card := seam.ConfigApplyCommand{CommandID: "c", Source: "permission_card", Patch: seam.ConfigPatch{AlwaysAllow: &seam.AlwaysAllowEdit{
			Rules: []seam.PermissionRule{allow},
			Stands: func(rules []seam.PermissionRule) bool {
				return !slices.ContainsFunc(rules, func(r seam.PermissionRule) bool {
					return reflect.DeepEqual(r, rule("mcp_server:a", seam.PermissionDeny))
				})
			}}}}
		prepared, err := a.prepareControlSnapshot(card, live)
		if err != nil || prepared.Receipt().Outcome != "applied" {
			t.Fatalf("%+v %v", prepared.Receipt(), err)
		}
		if live.Config.Security.Permissions = []seam.PermissionRule{ask, test.between}; test.rejected {
			live.Config.Security.Permissions = []seam.PermissionRule{test.between}
		}
		live.Revision++
		again, err := a.prepareControlSnapshot(cloneControlCommand(prepared.command), live)
		if err != nil {
			t.Fatal(err)
		}
		next, changes := again.Snapshot()
		if test.rejected {
			if r := again.Receipt(); changes || r.Outcome != "rejected" || r.ErrorCode != seam.CodeConfigConflict {
				t.Errorf("saved over a Deny: %+v", r)
			}
			continue
		}
		if want := []seam.PermissionRule{allow, test.between}; !changes || !reflect.DeepEqual(next.Config.Security.Permissions, want) {
			t.Errorf("saved %+v, want %+v", next.Config.Security.Permissions, want)
		}
	}
	// Nobody but the card has this door.
	a := NewAuthority(Defaults(), nil)
	for _, source := range []string{"admin", "agent"} {
		p, err := a.prepareControlSnapshot(seam.ConfigApplyCommand{CommandID: "c", Source: source,
			Patch: seam.ConfigPatch{AlwaysAllow: &seam.AlwaysAllowEdit{Rules: []seam.PermissionRule{allow}, Stands: func([]seam.PermissionRule) bool { return true }}}}, Snapshot{Config: Defaults(), Revision: 7})
		if err != nil || p.Receipt().Outcome != "rejected" {
			t.Errorf("%s saved it", source)
		}
	}
}
