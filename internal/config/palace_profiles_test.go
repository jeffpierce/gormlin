package config

// palace_profiles_test.go — targeted regression for the `palace.profiles` field
// (ruling 24 plus the prime's phase-2a shape). Each case protects a way a stored
// profile list could resolve two ways or name something the catalog cannot hold, which
// is what an identity field's validation is for.

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The default is EMPTY and non-nil, which is the state that makes a `profile` request
// a named refusal listing zero profiles rather than a silent empty match.
func TestDefaultPalaceProfilesIsEmptyAndNonNil(t *testing.T) {
	profiles := DefaultPalaceProfiles()
	if profiles == nil {
		t.Fatal("the default profile list is nil; a reader would have to branch on nil")
	}
	if len(profiles) != 0 {
		t.Fatalf("the default names %d profiles, want none", len(profiles))
	}
	if got := Defaults().PalaceProfiles; got == nil || len(got) != 0 {
		t.Fatalf("Defaults().PalaceProfiles = %v, want an empty non-nil list", got)
	}
}

// A validated list is admitted whole, including the deliberately-admitted case: a
// profile that declares NO database yet. That is a real operator state — the profile
// exists, the databases are not created — and refusing to store it would make the
// operator create databases before they can name a profile.
func TestPalaceProfilesAdmitsAValidListIncludingAnEmptyProfile(t *testing.T) {
	profiles := []seam.PalaceProfile{
		{Name: "rpg", Databases: []string{"rpg_project", "rpg_sessions"}, Standing: true},
		{Name: "solo", Databases: nil},
	}
	if err := validatePalaceProfiles(profiles); err != nil {
		t.Fatalf("a valid list was refused: %v", err)
	}
	cfg, err := applyPalaceProfilesPatch(Defaults(), profiles)
	if err != nil {
		t.Fatalf("the patch refused a valid list: %v", err)
	}
	if len(cfg.PalaceProfiles) != 2 || cfg.PalaceProfiles[0].Name != "rpg" ||
		!cfg.PalaceProfiles[0].Standing || cfg.PalaceProfiles[1].Name != "solo" {
		t.Fatalf("the applied list is not the patched list: %+v", cfg.PalaceProfiles)
	}
}

func TestPalaceProfilesRefusesAMalformedList(t *testing.T) {
	tooMany := make([]seam.PalaceProfile, seam.PalaceProfileMaxProfiles+1)
	for i := range tooMany {
		tooMany[i] = seam.PalaceProfile{Name: "p" + string(rune('a'+i%26)) + string(rune('a'+i/26))}
	}
	tooManyDatabases := make([]string, seam.PalaceProfileMaxDatabases+1)
	for i := range tooManyDatabases {
		tooManyDatabases[i] = "db" + string(rune('a'+i))
	}
	for _, row := range []struct {
		name     string
		profiles []seam.PalaceProfile
	}{
		{"blank name", []seam.PalaceProfile{{Name: ""}}},
		{"padded name", []seam.PalaceProfile{{Name: " rpg"}}},
		{"newline in name", []seam.PalaceProfile{{Name: "rpg\nsolo"}}},
		{"duplicate name", []seam.PalaceProfile{{Name: "rpg"}, {Name: "rpg"}}},
		{"blank database", []seam.PalaceProfile{{Name: "rpg", Databases: []string{""}}}},
		{"padded database", []seam.PalaceProfile{{Name: "rpg", Databases: []string{" main"}}}},
		{"path separator in database", []seam.PalaceProfile{{Name: "rpg", Databases: []string{"a/b"}}}},
		{"invalid role token", []seam.PalaceProfile{{Name: "rpg", Roles: &seam.PalaceBootstrapScope{Project: "rpg/project"}}}},
		{"duplicate database", []seam.PalaceProfile{{Name: "rpg", Databases: []string{"a", "a"}}}},
		{"past the profile bound", tooMany},
		{"past the database bound", []seam.PalaceProfile{{Name: "rpg", Databases: tooManyDatabases}}},
	} {
		t.Run(row.name, func(t *testing.T) {
			if err := validatePalaceProfiles(row.profiles); err == nil {
				t.Fatalf("%s was admitted", row.name)
			}
			if _, err := applyPalaceProfilesPatch(Defaults(), row.profiles); err == nil {
				t.Fatalf("%s was applied", row.name)
			}
		})
	}
}

// The stored value never aliases the caller's slices. The failure this prevents is two
// readers of one revision disagreeing after one of them sorts the list in place.
func TestPalaceProfilesDetachesTheCallersSlices(t *testing.T) {
	databases := []string{"rpg_project", "rpg_sessions"}
	profiles := []seam.PalaceProfile{{Name: "rpg", Databases: databases}}
	cfg, err := applyPalaceProfilesPatch(Defaults(), profiles)
	if err != nil {
		t.Fatal(err)
	}
	databases[0] = "someone_elses_db"
	profiles[0].Name = "renamed"
	if cfg.PalaceProfiles[0].Databases[0] != "rpg_project" || cfg.PalaceProfiles[0].Name != "rpg" {
		t.Fatalf("the stored profile followed the caller's mutation: %+v", cfg.PalaceProfiles)
	}
	// cloneConfig detaches too, or a snapshot handed to two consumers would share one
	// backing array.
	clone := cloneConfig(cfg)
	clone.PalaceProfiles[0].Databases[0] = "clobbered"
	if cfg.PalaceProfiles[0].Databases[0] != "rpg_project" {
		t.Fatalf("cloneConfig shares the profile databases: %+v", cfg.PalaceProfiles)
	}
}

// RULING 31's read: the boot enumeration takes the standing profiles in stored order,
// and nothing else. A second config field for the same selection is what the ruling
// refuses.
func TestStandingProfilesAreTheRulingThirtyOneRead(t *testing.T) {
	profiles := []seam.PalaceProfile{
		{Name: "rpg", Databases: []string{"rpg_project"}, Standing: true},
		{Name: "solo", Databases: []string{"solo_project"}},
		{Name: "ops", Databases: []string{"ops"}, Standing: true},
	}
	standing := seam.PalaceStandingProfiles(profiles)
	if len(standing) != 2 || standing[0].Name != "rpg" || standing[1].Name != "ops" {
		t.Fatalf("the standing read = %+v, want rpg and ops in stored order", standing)
	}
	standing[0].Databases[0] = "clobbered"
	if profiles[0].Databases[0] != "rpg_project" {
		t.Fatal("the standing read handed out the stored backing array")
	}
}

// An unchanged list is not an edit, in order as well as by membership: a reordered list
// IS a change, because the order is what a boot enumeration walks.
func TestPalaceProfilesChangedComparesOrderAndMembership(t *testing.T) {
	a := []seam.PalaceProfile{{Name: "x", Databases: []string{"1"}}, {Name: "y"}}
	same := []seam.PalaceProfile{{Name: "x", Databases: []string{"1"}}, {Name: "y"}}
	reordered := []seam.PalaceProfile{{Name: "y"}, {Name: "x", Databases: []string{"1"}}}
	if seam.PalaceProfilesChanged(a, same) {
		t.Error("an identical list read as an edit; every refresh would be one")
	}
	if !seam.PalaceProfilesChanged(a, reordered) {
		t.Error("a reordered list read as unchanged")
	}
	if !seam.PalaceProfilesChanged(a, a[:1]) {
		t.Error("a shorter list read as unchanged")
	}
	if !seam.PalaceProfilesChanged(a, []seam.PalaceProfile{{Name: "x", Databases: []string{"2"}}, {Name: "y"}}) {
		t.Error("a changed database read as unchanged")
	}
}
