package config

// palace_tool_face_test.go — W-native; no quarry provenance.
//
// Targeted regression support for one face's stored value, the failures that are
// about what gets PERSISTED rather than about the struct:
//
//  1. a listen address stored while the face is disabled, so a
//     later one-field "enabled: true" binds a listener the operator never checked;
//  2. a stored selection that aliases a caller's slice, so two readers of one
//     revision disagree about the served families;
//  3. an unchanged snapshot read as an edit, which would rebind the live listener
//     once per second (cmd/gormlin's config refresh).
//
// The list-wide cases (IDs, migration, the whole-list patch) live in
// palace_tool_faces_test.go.

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The ruled default, asserted field by field, because the prime's phase-2a
// ruling states the shape verbatim and a drift here changes what every fresh
// install gets.
func TestDefaultPalaceToolFaceIsTheRuledShape(t *testing.T) {
	face := DefaultPalaceToolFace()
	if face.Enabled {
		t.Error("the default face must be DISABLED: a face is a local listener and comes up only when an operator asks")
	}
	if face.ID != "local" || face.Label != "local" {
		t.Errorf("id/label = %q/%q, want local/local", face.ID, face.Label)
	}
	if face.Listen != "127.0.0.1:0" {
		t.Errorf("listen = %q, want %q", face.Listen, "127.0.0.1:0")
	}
	if face.Families == nil || len(face.Families) != 0 {
		t.Errorf("families = %v, want an empty non-nil list", face.Families)
	}
	if face.HookEnabled {
		t.Error("hook_enabled must default false")
	}
	// Defaults() must carry exactly this one face, or a fresh install stores a
	// list with no usable entry.
	got := Defaults().PalaceToolFaces
	if len(got) != 1 || got[0].ID != face.ID || got[0].Listen != face.Listen {
		t.Errorf("Defaults().PalaceToolFaces = %+v, want one entry matching %+v", got, face)
	}
}

// A face binds loopback by default. Any other address, including a name or an
// empty host, needs the face's explicit allow_remote flag (Jeff, 2026-11-01).
func TestPalaceToolFaceNeedsAllowRemoteOffLoopback(t *testing.T) {
	for _, listen := range []string{"0.0.0.0:7777", ":7777", "192.168.1.10:7777", "example.com:7777", "localhost:7777"} {
		for _, enabled := range []bool{false, true} {
			face := DefaultPalaceToolFace()
			face.Enabled, face.Listen, face.Role = enabled, listen, "agent:prime:main"
			if err := validatePalaceToolFace(face); err == nil {
				t.Errorf("listen %q with enabled=%v was accepted without allow_remote", listen, enabled)
			}
			face.AllowRemote = true
			if err := validatePalaceToolFace(face); err != nil {
				t.Errorf("listen %q with allow_remote and enabled=%v was refused: %v", listen, enabled, err)
			}
		}
	}
	loopback := DefaultPalaceToolFace()
	loopback.Listen = "127.0.0.1:7777"
	if err := validatePalaceToolFace(loopback); err != nil {
		t.Errorf("an explicit loopback address was refused: %v", err)
	}
	loopback.Enabled = true
	if err := validatePalaceToolFace(loopback); err == nil {
		t.Error("an enabled face with no role was accepted")
	}
}
func TestPalaceToolFaceRefusesAMalformedSelection(t *testing.T) {
	rows := []struct {
		name string
		mut  func(*seam.FaceConfig)
	}{
		{"a label with a newline", func(f *seam.FaceConfig) { f.Label = "one\ntwo" }},
		{"a label past the bound", func(f *seam.FaceConfig) { f.Label = string(make([]byte, palaceToolFaceMaxLabel+1)) }},
		{"a blank family name", func(f *seam.FaceConfig) { f.Families = []string{"palace_memory", ""} }},
		{"a padded family name", func(f *seam.FaceConfig) { f.Families = []string{" palace_memory"} }},
		{"a duplicate family name", func(f *seam.FaceConfig) { f.Families = []string{"palace_memory", "palace_memory"} }},
		{"more families than are stored", func(f *seam.FaceConfig) {
			names := make([]string, palaceToolFaceMaxFamilies+1)
			for i := range names {
				names[i] = string(rune('a' + i))
			}
			f.Families = names
		}},
	}
	for _, row := range rows {
		face := DefaultPalaceToolFace()
		row.mut(&face)
		if err := validatePalaceToolFace(face); err == nil {
			t.Errorf("%s was admitted", row.name)
		}
	}
}

// cloneConfig must reach each face's Families slice and Access table; it is the
// path every snapshot delivery takes.
func TestCloneConfigDetachesTheFaceFamiliesAndAccess(t *testing.T) {
	cfg := Defaults()
	cfg.PalaceToolFaces[0].Families = []string{"palace_memory"}
	cfg.PalaceToolFaces[0].Access = seam.PalaceFaceAccess{Databases: map[string]seam.PalaceAccessLevel{"gormlin": seam.PalaceAccessWrite}}
	clone := cloneConfig(cfg)
	clone.PalaceToolFaces[0].Families[0] = "mutated"
	clone.PalaceToolFaces[0].Access.Databases["gormlin"] = seam.PalaceAccessNone
	if cfg.PalaceToolFaces[0].Families[0] != "palace_memory" {
		t.Fatal("cloneConfig shares a face's families slice with its source")
	}
	if cfg.PalaceToolFaces[0].Access.Databases["gormlin"] != seam.PalaceAccessWrite {
		t.Fatal("cloneConfig shares a face's access table with its source")
	}
}

// Change detection is what stops the once-per-second refresh from rebinding the
// listener. Each row is a field the face acts on, plus the cases that must NOT
// count as a change.
func TestPalaceToolFaceChangedSeesEveryFieldTheFaceActsOn(t *testing.T) {
	base := seam.FaceConfig{Enabled: true, Label: "a", Listen: "127.0.0.1:1",
		Families: []string{"palace_memory", "palace_recall"}, HookEnabled: false}

	if PalaceToolFaceChanged(base, base) {
		t.Fatal("an unchanged selection reads as an edit; the config refresh would rebind the listener every second")
	}
	same := base
	same.Families = []string{"palace_memory", "palace_recall"}
	if PalaceToolFaceChanged(base, same) {
		t.Fatal("an equal-but-distinct families slice reads as an edit")
	}

	changes := map[string]func(*seam.FaceConfig){
		"enabled":          func(f *seam.FaceConfig) { f.Enabled = false },
		"label":            func(f *seam.FaceConfig) { f.Label = "b" },
		"listen":           func(f *seam.FaceConfig) { f.Listen = "127.0.0.1:2" },
		"hook":             func(f *seam.FaceConfig) { f.HookEnabled = true },
		"family added":     func(f *seam.FaceConfig) { f.Families = []string{"palace_memory", "palace_recall", "palace_graph"} },
		"family gone":      func(f *seam.FaceConfig) { f.Families = []string{"palace_memory"} },
		"family reordered": func(f *seam.FaceConfig) { f.Families = []string{"palace_recall", "palace_memory"} },
	}
	for name, mut := range changes {
		next := base
		next.Families = append([]string(nil), base.Families...)
		mut(&next)
		if !PalaceToolFaceChanged(base, next) {
			t.Errorf("a changed %s did not read as an edit, so the face would keep serving the old selection", name)
		}
	}
}

// An access-only edit must NOT read as a listener change: it swaps the policy
// snapshot without a rebind (docs/contracts/palace-face-access.md section 3).
func TestAccessOnlyEditIsNotAListenerChange(t *testing.T) {
	before := DefaultPalaceToolFace()
	after := before
	after.Access = seam.PalaceFaceAccess{Default: seam.PalaceAccessWrite}
	if PalaceToolFaceChanged(before, after) {
		t.Fatal("an access-only edit read as a listener change and would rebind the face")
	}
	if !PalaceToolFacesChanged([]seam.FaceConfig{before}, []seam.FaceConfig{after}) {
		t.Fatal("an access-only edit did not read as a change to the list")
	}
}
