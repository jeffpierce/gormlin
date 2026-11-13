package main

// toolface_config_test.go — the live-edit trigger for the Palace face LIST,
// exercised against REAL bound faces on loopback with ephemeral ports.
//
// Gormlin-native; nothing ported. Named split of toolface_headless_test.go at
// the same boundary its production file has.
//
// Every row here binds real listeners and closes them, exactly as
// toolface_headless_test.go's rows do. Nothing reads the project lead's profile, nothing
// opens a window, and no fixed port is used.

import (
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolface"
)

// storedFaceSnapshot is one configuration snapshot carrying a face list, which is
// all the consumer reads.
func storedFaceSnapshot(revision uint64, faces ...seam.FaceConfig) config.Snapshot {
	cfg := config.Defaults()
	cfg.PalaceToolFaces = faces
	return config.Snapshot{Revision: revision, Config: cfg}
}

func witnessFace(id string) seam.FaceConfig {
	return seam.FaceConfig{ID: id, Enabled: true, Label: id + "-label", Listen: "127.0.0.1:0", Role: "agent:prime:main"}
}

// boundFaces brings up one real face per id and returns the set with the list it
// came up with.
func boundFaces(t *testing.T, ids ...string) (*toolface.FaceSet, []seam.FaceConfig) {
	t.Helper()
	var applied []seam.FaceConfig
	for _, id := range ids {
		applied = append(applied, witnessFace(id))
	}
	set, err := toolface.StartSet(toolface.SetConfig{Name: "gormlin-palace", Version: "test", RoleTools: faceRoleTools(nil)}, applied, 1, "launch-flag")
	if err != nil {
		t.Fatalf("the faces did not bind: %v", err)
	}
	t.Cleanup(set.Close)
	for _, state := range set.States() {
		if !state.Serving || strings.HasSuffix(state.Address, ":0") {
			t.Fatalf("a face must report the port it actually got: %+v", state)
		}
	}
	return set, applied
}

func faceState(t *testing.T, set *toolface.FaceSet, id string) seam.FaceState {
	t.Helper()
	for _, state := range set.States() {
		if state.ID == id {
			return state
		}
	}
	t.Fatalf("no face %q in %+v", id, set.States())
	return seam.FaceState{}
}

// The leg itself: an edit of a face's label through the config authority's
// consumer rebinds THAT face, reports both addresses, and leaves its sibling on
// the port it had.
func TestAToolFaceEditRebindsOnlyThatFace(t *testing.T) {
	set, applied := boundFaces(t, "codex", "claude")
	codexBefore, claudeBefore := faceState(t, set, "codex"), faceState(t, set, "claude")

	wanted := []seam.FaceConfig{applied[0], applied[1]}
	wanted[0].Label = "rebound"
	if err := toolFaceRebinder(set, applied, nil)(storedFaceSnapshot(9, wanted...)); err != nil {
		t.Fatalf("the rebind refused a loopback address: %v", err)
	}

	codex := faceState(t, set, "codex")
	if !codex.Serving || codex.Address == codexBefore.Address || strings.HasSuffix(codex.Address, ":0") {
		t.Fatalf("the edited face did not move to an address it bound: before %s, now %+v", codexBefore.Address, codex)
	}
	if codex.PreviousAddress != codexBefore.Address || codex.ConfigRevision != 9 ||
		codex.Source != "configuration" || codex.Label != "rebound" {
		t.Errorf("state = %+v, want previous %s, config_revision 9, source configuration, the edited label",
			codex, codexBefore.Address)
	}
	if claude := faceState(t, set, "claude"); claude.Address != claudeBefore.Address || claude.PreviousAddress != "" {
		t.Errorf("the sibling face was touched by an edit to another face: %+v", claude)
	}
}

// The load-bearing negative: config.Authority delivers EVERY snapshot, including
// the unchanged one the once-per-second refresh reads. An unchanged delivery must
// not touch any listener.
func TestUnchangedSnapshotsDoNotRebindTheFaces(t *testing.T) {
	set, applied := boundFaces(t, "codex")
	before := faceState(t, set, "codex")
	apply := toolFaceRebinder(set, applied, nil)

	for i := uint64(1); i <= 5; i++ {
		if err := apply(storedFaceSnapshot(i, applied...)); err != nil {
			t.Fatalf("an unchanged snapshot produced an error: %v", err)
		}
	}
	state := faceState(t, set, "codex")
	if state.Address != before.Address || state.PreviousAddress != "" {
		t.Fatalf("the listener moved from %s to %s with no edit; the config refresh would churn the port every second",
			before.Address, state.Address)
	}
	if state.Source != "launch-flag" || state.ConfigRevision != 1 {
		t.Errorf("state = %+v: an unchanged snapshot must not restamp the face's provenance", state)
	}
}

// An access-only edit reaches the face as a gate swap: same listener, no previous
// address, and the active access in the state is the saved one.
func TestAnAccessOnlyEditSwapsTheGateWithoutARebind(t *testing.T) {
	set, applied := boundFaces(t, "codex")
	before := faceState(t, set, "codex")

	wanted := applied[0]
	wanted.Access = seam.PalaceFaceAccess{Default: seam.PalaceAccessRead,
		Databases: map[string]seam.PalaceAccessLevel{"gormlin_bugs": seam.PalaceAccessWrite}}
	if err := toolFaceRebinder(set, applied, nil)(storedFaceSnapshot(6, wanted)); err != nil {
		t.Fatal(err)
	}
	after := faceState(t, set, "codex")
	if after.Address != before.Address || after.PreviousAddress != "" {
		t.Fatalf("an access-only edit rebound the listener: %+v", after)
	}
	if after.Access.Level("gormlin_bugs") != seam.PalaceAccessWrite || after.Access.Level("prime") != seam.PalaceAccessRead {
		t.Errorf("the active access is not the saved table: %+v", after.Access)
	}
}

// A startup flag is not silently re-applied, and a delivery is not an edit: a
// face that came up from --tool-face keeps serving through a revision that
// carries the stored list the boot read, and an edit of that list replaces it
// once.
func TestALaunchFlagFaceServesUntilTheStoredListIsEdited(t *testing.T) {
	set, _ := boundFaces(t, "flagged") // source launch-flag
	flagged := faceState(t, set, "flagged")
	apply := toolFaceRebinder(set, nil, nil) // the boot read an empty stored list

	if err := apply(storedFaceSnapshot(3)); err != nil {
		t.Fatal(err)
	}
	if state := faceState(t, set, "flagged"); !state.Serving || state.Address != flagged.Address || state.Source != "launch-flag" {
		t.Fatalf("a revision that did not edit palace_tool_faces stopped the launch-flag face: %+v", state)
	}

	stored := witnessFace("codex")
	stored.Families = []string{"palace_memory"}
	if err := apply(storedFaceSnapshot(4, stored)); err != nil {
		t.Fatal(err)
	}
	states := set.States()
	if len(states) != 1 || states[0].ID != "codex" || states[0].Source != "configuration" || !states[0].Serving {
		t.Fatalf("the edited stored list did not replace the flag face: %+v", states)
	}
	first := states[0].Address
	// Delivered again unchanged: exactly one reconcile, so the baseline advanced.
	if err := apply(storedFaceSnapshot(5, stored)); err != nil {
		t.Fatal(err)
	}
	if second := faceState(t, set, "codex"); second.Address != first {
		t.Fatalf("the same stored list rebound a second time: %s then %s", first, second.Address)
	}
}

// A refused edit leaves the previous listener serving, returns a non-blocking
// consumer error so the apply receipt carries it while every other reader of the
// configuration keeps working, and does NOT advance the baseline.
func TestARefusedRebindKeepsTheFaceAndStaysRefused(t *testing.T) {
	set, applied := boundFaces(t, "codex")
	before := faceState(t, set, "codex").Address
	bad := applied[0]
	bad.Listen = "not-a-host-port"
	apply := toolFaceRebinder(set, applied, nil)

	err := apply(storedFaceSnapshot(2, bad))
	if err == nil {
		t.Fatal("a malformed address was accepted by the rebind consumer")
	}
	var nonBlocking *config.NonBlockingConsumerError
	if !errors.As(err, &nonBlocking) {
		t.Fatalf("a refused rebind returned %T (%v); a blocking error makes every configuration read fail", err, err)
	}
	if state := faceState(t, set, "codex"); !state.Serving || state.Address != before {
		t.Fatalf("a refused rebind cost the operator the face they had: %+v", state)
	}
	if again := apply(storedFaceSnapshot(3, bad)); again == nil {
		t.Fatal("the refused value became the new baseline, so the next delivery reported success")
	}
	if state := faceState(t, set, "codex"); state.Address != before {
		t.Fatalf("the face moved after two refusals: %+v", state)
	}
}

// Disabling a face through configuration stops its listener and says so, rather
// than leaving a port accepting after the operator turned it off.
func TestDisablingAFaceThroughConfigurationStopsTheListener(t *testing.T) {
	set, applied := boundFaces(t, "codex")
	before := faceState(t, set, "codex").Address
	off := applied[0]
	off.Enabled = false
	if err := toolFaceRebinder(set, applied, nil)(storedFaceSnapshot(7, off)); err != nil {
		t.Fatal(err)
	}
	state := faceState(t, set, "codex")
	if state.Serving || state.Address != "" || state.PreviousAddress != before {
		t.Fatalf("a disabled face still reports an address, or lost its handoff: %+v", state)
	}
}

// An unwatched composition is a valid state and must not panic: the face tests and
// any path with no authority pass nil for both.
func TestWatchToolFaceConfigWithoutAnAuthorityOrSetIsSilent(t *testing.T) {
	watchToolFaceConfig(nil, nil, nil, nil)
	set, applied := boundFaces(t, "codex")
	watchToolFaceConfig(nil, set, applied, nil)
	if !faceState(t, set, "codex").Serving {
		t.Fatal("an unwatched face stopped serving")
	}
}

// The startup reader: no flag reads the stored list and names it, a flag wins
// outright and names itself, and neither invents a face out of a disabled list.
func TestToolFaceSelectionPrecedence(t *testing.T) {
	stored := []seam.FaceConfig{{ID: "stored", Enabled: true, Label: "stored", Listen: "127.0.0.1:9",
		Families: []string{"palace_memory"}, HookEnabled: true}}

	faces, source := toolFaceSelection(cliFlags{}, stored)
	if len(faces) != 1 || !faces[0].Enabled || faces[0].ID != "stored" || faces[0].Listen != "127.0.0.1:9" || source != "configuration" {
		t.Fatalf("no flag must read the stored list: %+v source %q", faces, source)
	}
	faces[0].Families[0] = "mutated"
	if stored[0].Families[0] != "palace_memory" {
		t.Fatal("the selection aliases the configuration snapshot's slice")
	}

	flagged, source := toolFaceSelection(cliFlags{toolFace: "127.0.0.1:1", toolFaceLabel: "flagged"}, stored)
	if len(flagged) != 1 || flagged[0].Listen != "127.0.0.1:1" || flagged[0].Label != "flagged" ||
		flagged[0].ID != "flagged" || source != "launch-flag" {
		t.Fatalf("an explicit --tool-face must win and carry an id: %+v source %q", flagged, source)
	}
	if len(flagged[0].Families) != 0 || flagged[0].HookEnabled || flagged[0].Access.Default != "" || len(flagged[0].Access.Databases) != 0 {
		t.Fatalf("the flag path took stored fields or invented an access table: %+v", flagged[0])
	}
	if id := toolFaceFlagIDFor(t, "has spaces"); id != "launch-flag" {
		t.Errorf("a label that is not a token must not become the id: %q", id)
	}

	off := []seam.FaceConfig{stored[0]}
	off[0].Enabled = false
	if faces, source := toolFaceSelection(cliFlags{}, off); len(faces) != 0 || source != "" {
		t.Fatalf("a list with no enabled face must stay empty and claim no source: %+v source %q", faces, source)
	}
}

func toolFaceFlagIDFor(t *testing.T, label string) string {
	t.Helper()
	faces, _ := toolFaceSelection(cliFlags{toolFace: "127.0.0.1:1", toolFaceLabel: label}, nil)
	return faces[0].ID
}
