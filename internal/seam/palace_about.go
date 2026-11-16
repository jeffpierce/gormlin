package seam

// PalaceAboutDatabase is the database a new profile's setup creates for notes
// about the person: the same name on every install, never derived from what the
// person is called.
const PalaceAboutDatabase = "about"

// PalaceSetupProfile is the Palace profile a new profile's setup writes to route
// the about role to PalaceAboutDatabase. Its about role is the install-wide about
// routing: bootstrap fills an about role that the workspace, a named profile and
// an explicit scope all leave empty from this profile. Every other role beyond an
// agent's own personal database is routed only when someone sets it.
const PalaceSetupProfile = "setup"

// SetupAboutProfile is the profile setup writes: the about role, nothing else.
func SetupAboutProfile() PalaceProfile {
	return PalaceProfile{Name: PalaceSetupProfile, Databases: []string{PalaceAboutDatabase},
		Roles: &PalaceBootstrapScope{About: PalaceAboutDatabase}}
}

// SetupAboutDatabase is the database the setup profile routes the about role to,
// or "" when no setup profile routes it.
func SetupAboutDatabase(profiles []PalaceProfile) string {
	for _, profile := range profiles {
		if profile.Name == PalaceSetupProfile && profile.Roles != nil {
			return profile.Roles.About
		}
	}
	return ""
}

// RoutedAboutProfile names the first profile that routes the about role, and the
// database it routes it to; both are "" when no profile does.
func RoutedAboutProfile(profiles []PalaceProfile) (string, string) {
	for _, profile := range profiles {
		if profile.Roles != nil && profile.Roles.About != "" {
			return profile.Name, profile.Roles.About
		}
	}
	return "", ""
}
