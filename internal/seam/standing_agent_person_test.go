package seam

import "testing"

// The identity text is the entries' own text when the person gave no name and
// setup routed no about role, and gains one Person section otherwise.
func TestEffectiveInstructionsNamesThePersonOnlyWhenSet(t *testing.T) {
	var none *StandingAgentDefinition
	if got := none.EffectiveInstructions(); got != "" {
		t.Fatalf("nil definition = %q", got)
	}
	for _, row := range []struct {
		name string
		def  StandingAgentDefinition
		want string
	}{
		{"neither", StandingAgentDefinition{Instructions: "Soul:\nS"}, "Soul:\nS"},
		{"name", StandingAgentDefinition{Instructions: "Soul:\nS", PersonName: "Zoë"},
			"Soul:\nS\n\nPerson:\nThe person you work with asks to be called Zoë."},
		{"about", StandingAgentDefinition{Instructions: "Soul:\nS", AboutDatabase: "about"},
			"Soul:\nS\n\nPerson:\nKeep notes about the person you work with in the Palace database for the about role."},
		{"both", StandingAgentDefinition{Instructions: "Soul:\nS", PersonName: "李雷", AboutDatabase: "about"},
			"Soul:\nS\n\nPerson:\nThe person you work with asks to be called 李雷. Keep notes about them in the Palace database for the about role."},
		{"name without entries", StandingAgentDefinition{PersonName: "李雷"},
			"Person:\nThe person you work with asks to be called 李雷."},
	} {
		def := row.def
		if got := def.EffectiveInstructions(); got != row.want {
			t.Errorf("%s = %q, want %q", row.name, got, row.want)
		}
		if clone := CloneStandingAgentDefinition(&def); clone.EffectiveInstructions() != row.want {
			t.Errorf("%s: a cloned definition changed the text", row.name)
		}
	}
}

// Only a profile named setup supplies the install-wide about database; any
// profile routing about counts as already routed.
func TestSetupAboutProfileLookups(t *testing.T) {
	setup := SetupAboutProfile()
	if setup.Name != PalaceSetupProfile || setup.Roles == nil || setup.Roles.About != PalaceAboutDatabase || len(setup.Databases) != 1 {
		t.Fatalf("setup profile = %+v", setup)
	}
	if err := ValidatePalaceProfiles([]PalaceProfile{setup}); err != nil {
		t.Fatalf("setup profile is not admissible: %v", err)
	}
	other := PalaceProfile{Name: "rpg", Roles: &PalaceBootstrapScope{About: "notes"}}
	if got := SetupAboutDatabase([]PalaceProfile{other}); got != "" {
		t.Fatalf("a non-setup profile supplied the about database %q", got)
	}
	if got := SetupAboutDatabase([]PalaceProfile{other, setup}); got != PalaceAboutDatabase {
		t.Fatalf("setup about = %q", got)
	}
	if name, database := RoutedAboutProfile([]PalaceProfile{{Name: "plain"}, other}); name != "rpg" || database != "notes" {
		t.Fatalf("routed about = %q %q", name, database)
	}
}
