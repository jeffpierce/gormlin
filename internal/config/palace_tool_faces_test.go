package config

// palace_tool_faces_test.go — targeted regression support for the face LIST's
// validation, its whole-list apply and ruling 70's note, per
// docs/contracts/palace-face-access.md section 3. The migration rules are in
// palace_tool_faces_migrate_test.go; the persisted round trip through a real
// settings.json is in palace_tool_faces_store_test.go.

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// twoFaces is a valid pair: distinct IDs and distinct non-zero addresses.
func twoFaces() []seam.FaceConfig {
	return []seam.FaceConfig{
		{ID: "codex", Enabled: true, Label: "codex", Listen: "127.0.0.1:52219", Families: []string{"palace_memory"}, Role: "agent:prime:main",
			Access: seam.PalaceFaceAccess{Default: seam.PalaceAccessRead,
				Databases: map[string]seam.PalaceAccessLevel{"gormlin": seam.PalaceAccessWrite}}},
		{ID: "prime", Enabled: true, Label: "prime", Listen: "127.0.0.1:52220", Families: []string{"palace_memory"}, Role: "agent:prime:main"},
	}
}

// Each refusal names the face it is about, so the receipt and the log point at the
// face to fix. Every row is a case the contract's validation list names.
func TestValidatePalaceToolFacesRefusesWithTheFaceNamed(t *testing.T) {
	rows := []struct {
		name string
		mut  func([]seam.FaceConfig) []seam.FaceConfig
		want string
	}{
		{"a blank id", func(f []seam.FaceConfig) []seam.FaceConfig { f[1].ID = ""; return f }, "blank id"},
		{"a padded id", func(f []seam.FaceConfig) []seam.FaceConfig { f[1].ID = " prime"; return f }, "padded"},
		{"a non-token id", func(f []seam.FaceConfig) []seam.FaceConfig { f[1].ID = "pri me"; return f }, "not a token"},
		{"duplicate ids", func(f []seam.FaceConfig) []seam.FaceConfig { f[1].ID = "codex"; return f }, `"codex" twice`},
		{"two faces on one listen address", func(f []seam.FaceConfig) []seam.FaceConfig {
			f[1].Listen = "127.0.0.1:52219"
			return f
		}, "both listen on 127.0.0.1:52219"},
		{"an invalid access level", func(f []seam.FaceConfig) []seam.FaceConfig {
			f[0].Access.Databases["gormlin"] = "admin"
			return f
		}, `face "codex"`},
		{"hook on a face where a database is none", func(f []seam.FaceConfig) []seam.FaceConfig {
			f[0].HookEnabled = true
			f[0].Access.Databases["gormlin"] = seam.PalaceAccessNone
			return f
		}, `face "codex": hook_enabled`},
		{"palace_backup on a face where a database is none", func(f []seam.FaceConfig) []seam.FaceConfig {
			f[0].Families = []string{"palace_backup"}
			f[0].Access.Databases["gormlin"] = seam.PalaceAccessNone
			return f
		}, `face "codex": palace_backup`},
		{"an invalid listen address", func(f []seam.FaceConfig) []seam.FaceConfig {
			f[1].Listen = "no-port"
			return f
		}, `face "prime"`},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			err := validatePalaceToolFaces(row.mut(twoFaces()))
			if err == nil {
				t.Fatal("the list was admitted")
			}
			if !strings.Contains(err.Error(), row.want) {
				t.Fatalf("refusal %q does not name the face and cause %q", err.Error(), row.want)
			}
		})
	}
}

// Ephemeral ports never conflict: two port-0 faces are two different OS-chosen
// ports, so both are admitted.
func TestTwoEphemeralFacesNeverConflict(t *testing.T) {
	faces := twoFaces()
	faces[0].Listen = "127.0.0.1:0"
	faces[1].Listen = "127.0.0.1:0"
	if err := validatePalaceToolFaces(faces); err != nil {
		t.Fatalf("two port-0 faces were refused: %v", err)
	}
}

// The patch is one whole-list swap, and the stored list shares nothing with the
// caller's list: a later edit of the caller's slice or access map changes nothing.
func TestPalaceToolFacesPatchIsAWholeListSwapWithDeepCopies(t *testing.T) {
	faces := twoFaces()[:1]
	next, err := applyPalaceToolFacesPatch(Defaults(), faces)
	if err != nil {
		t.Fatal(err)
	}
	if len(next.PalaceToolFaces) != 1 || next.PalaceToolFaces[0].ID != "codex" {
		t.Fatalf("the list was not swapped whole: %+v", next.PalaceToolFaces)
	}
	faces[0].Families[0] = "mutated"
	faces[0].Access.Databases["gormlin"] = seam.PalaceAccessNone
	if next.PalaceToolFaces[0].Families[0] != "palace_memory" ||
		next.PalaceToolFaces[0].Access.Databases["gormlin"] != seam.PalaceAccessWrite {
		t.Fatalf("the stored list aliases the caller's slice or access map: %+v", next.PalaceToolFaces[0])
	}
	empty, err := applyPalaceToolFacesPatch(Defaults(), []seam.FaceConfig{})
	if err != nil || empty.PalaceToolFaces == nil || len(empty.PalaceToolFaces) != 0 {
		t.Fatalf("an explicit empty list did not apply as no faces: %+v %v", empty.PalaceToolFaces, err)
	}
}

// Ruling 70 for the list: enabling a face this boot did not compose adds the note
// ONCE to an applied receipt, however many faces the edit enables. A disable, or an
// edit that keeps an enabled face enabled, adds nothing.
func TestEnablingAFaceByListEditGetsTheNextStartNoteOnce(t *testing.T) {
	a := NewAuthority(Defaults(), nil)
	a.SetPalaceToolFaceRuntimePresent(false)
	disabled := DefaultPalaceToolFaces()
	enabledLocal := DefaultPalaceToolFaces()
	enabledLocal[0].Enabled = true
	twoOn := append(DefaultPalaceToolFaces(), twoFaces()...)
	twoOn[0].Enabled = true

	cases := []struct {
		name          string
		before, after []seam.FaceConfig
		wantNote      int
	}{
		{"enable the default face", disabled, enabledLocal, 1},
		{"enable two faces in one edit", disabled, twoOn, 1},
		{"keep an enabled face enabled", enabledLocal, enabledLocal, 0},
		{"disable the face", enabledLocal, disabled, 0},
	}
	for _, c := range cases {
		receipt := seam.ConfigApplyReceipt{Outcome: "applied"}
		a.notePalaceToolFacesNextStart(&receipt, c.before, c.after)
		if got := strings.Count(receipt.Message, PalaceToolFaceNextStartNote); got != c.wantNote {
			t.Errorf("%s: note count = %d, want %d", c.name, got, c.wantNote)
		}
	}
}
