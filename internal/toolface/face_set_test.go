// Gormlin-native; nothing ported.
//
// Regression rows for the face LIST: each entry its own listener and gate, one
// face failing to bind without stopping its siblings, and add/remove starting or
// stopping only that face.
package toolface

import (
	"net"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func stateByID(t *testing.T, set *FaceSet, id string) seam.FaceState {
	t.Helper()
	for _, state := range set.States() {
		if state.ID == id {
			return state
		}
	}
	t.Fatalf("no state for face %q in %+v", id, set.States())
	return seam.FaceState{}
}

func TestFaceSetOneFaceFailingToBindDoesNotStopItsSiblings(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	memory := &stampingMemory{}
	good := accessFace("good", seam.PalaceFaceAccess{Default: seam.PalaceAccessWrite})
	bad := accessFace("bad", seam.PalaceFaceAccess{})
	bad.Listen = taken.Addr().String()

	set, err := StartSet(SetConfig{Deps: FamilyDeps{Memory: memory}, ReadPermissionTier: fullPermissionTierReader(), RoleTools: testRoleTools, Name: "gormlin-palace", Version: "test"},
		[]seam.FaceConfig{bad, good}, 5, "test")
	defer set.Close()
	if err == nil || !strings.Contains(err.Error(), `"bad"`) {
		t.Fatalf("the failing face must be named in the error: %v", err)
	}
	badState, goodState := stateByID(t, set, "bad"), stateByID(t, set, "good")
	if badState.Serving || badState.Cause == "" {
		t.Errorf("the failed face must report its own cause: %+v", badState)
	}
	if !goodState.Serving || goodState.Cause != "" {
		t.Fatalf("a sibling was stopped by the failure: %+v", goodState)
	}
	if _, isErr := toolText(t, goodState.Address, saveToPrime); isErr {
		t.Error("the sibling face does not serve")
	}
	if got := set.States(); len(got) != 2 || got[0].ID != "bad" || got[1].ID != "good" {
		t.Errorf("states must follow the configured order: %+v", got)
	}
}

func TestFaceSetAddAndRemoveStartAndStopOnlyThatFace(t *testing.T) {
	memory := &stampingMemory{}
	a := accessFace("a", seam.PalaceFaceAccess{})
	b := accessFace("b", seam.PalaceFaceAccess{Default: seam.PalaceAccessWrite})
	set, err := StartSet(SetConfig{Deps: FamilyDeps{Memory: memory}, ReadPermissionTier: fullPermissionTierReader(), RoleTools: testRoleTools}, []seam.FaceConfig{a}, 1, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer set.Close()
	aBefore := stateByID(t, set, "a")

	if err := set.Apply([]seam.FaceConfig{a, b}, 2, "live-edit"); err != nil {
		t.Fatal(err)
	}
	bState := stateByID(t, set, "b")
	if !bState.Serving || stateByID(t, set, "a").Address != aBefore.Address {
		t.Fatalf("adding b must start b and leave a alone: a=%+v b=%+v", stateByID(t, set, "a"), bState)
	}
	// Different gates on different ports.
	if _, isErr := toolText(t, aBefore.Address, saveToPrime); !isErr {
		t.Error("face a (default read) accepted a save")
	}
	if _, isErr := toolText(t, bState.Address, saveToPrime); isErr {
		t.Error("face b (default write) refused a save")
	}

	// An access-only edit to b swaps b's gate and leaves a's listener alone.
	b.Access = seam.PalaceFaceAccess{}
	if err := set.Apply([]seam.FaceConfig{a, b}, 3, "live-edit"); err != nil {
		t.Fatal(err)
	}
	if now := stateByID(t, set, "b"); now.Address != bState.Address || now.Access.Level("prime") != seam.PalaceAccessRead {
		t.Fatalf("b's access-only edit rebound or did not apply: %+v", now)
	}

	if err := set.Apply([]seam.FaceConfig{b}, 4, "live-edit"); err != nil {
		t.Fatal(err)
	}
	if got := set.States(); len(got) != 1 || got[0].ID != "b" || !got[0].Serving {
		t.Fatalf("removing a must leave exactly b serving: %+v", got)
	}
	if conn, err := net.Dial("tcp", aBefore.Address); err == nil {
		conn.Close()
		t.Fatalf("removed face a is still accepting on %s", aBefore.Address)
	}
}

// A closed set stays closed: a list delivered after Close (a configuration
// delivery already in flight) starts no listener, and each OnClose release runs
// once, including one registered after Close.
func TestFaceSetAppliesNothingAfterClose(t *testing.T) {
	set, err := StartSet(SetConfig{Deps: FamilyDeps{Memory: &stampingMemory{}}, ReadPermissionTier: fullPermissionTierReader(), RoleTools: testRoleTools},
		[]seam.FaceConfig{accessFace("a", seam.PalaceFaceAccess{})}, 1, "test")
	if err != nil {
		t.Fatal(err)
	}
	released := 0
	set.OnClose(func() { released++ })
	set.Close()
	set.Close()
	if err := set.Apply([]seam.FaceConfig{accessFace("b", seam.PalaceFaceAccess{})}, 2, "live-edit"); err != nil {
		t.Fatal(err)
	}
	if states := set.States(); len(states) != 0 {
		t.Fatalf("a closed set started a face from a later list: %+v", states)
	}
	set.OnClose(func() { released++ })
	if released != 2 {
		t.Fatalf("releases ran %d times, want once per registration", released)
	}
}

func TestFaceSetRefusesAnEntryWithNoIdOrADuplicateId(t *testing.T) {
	good := accessFace("one", seam.PalaceFaceAccess{})
	noID := accessFace("", seam.PalaceFaceAccess{})
	dupe := accessFace("one", seam.PalaceFaceAccess{})
	set, err := StartSet(SetConfig{Deps: FamilyDeps{Memory: &stampingMemory{}}, ReadPermissionTier: fullPermissionTierReader(), RoleTools: testRoleTools},
		[]seam.FaceConfig{good, noID, dupe}, 1, "test")
	defer set.Close()
	if err == nil {
		t.Fatal("an entry with no id and a duplicate id must be reported")
	}
	states := set.States()
	if len(states) != 3 || !states[0].Serving || states[1].Cause == "" || states[2].Cause == "" {
		t.Fatalf("the good face must serve and both refused entries must show a cause: %+v", states)
	}
}
