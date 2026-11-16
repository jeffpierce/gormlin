package main

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// setupAboutRole gives a new profile the about database and routes the about
// role to it, once, just before the Palace profile catalog is first written
// (bindPalaceProfiles). A profile is new when this start created its settings,
// its Palace profile catalog was never initialized, and no database but agents
// holds a memory. Every other profile is an existing one and is left exactly as
// it is. On a new profile:
//   - a profile that already routes the about role, to any database, is left
//     as it is and reported;
//   - a Palace whose databases hold memories is not a new Palace, so nothing
//     is created or routed (an about database with memories is someone's data,
//     routed only by the person);
//   - otherwise "about" is created, or an empty one is used as it is, and the
//     setup profile is added through the configuration authority, so the saved
//     list and the native catalog it then initializes are the same list.
func setupAboutRole(ctx context.Context, palace *palacestore.Store, authority *config.Authority, log *slog.Logger) {
	if palace == nil || !authority.CreatedNew() {
		return
	}
	attrs := []any{"module", string(seam.ModulePalace), "role", "about", "profile", seam.PalaceSetupProfile, "database", seam.PalaceAboutDatabase}
	if _, _, ready, err := palace.ReadPalaceProfiles(ctx); err != nil || ready {
		log.Debug("palace about role not set up", append(attrs, "cause", "profile_catalog_already_initialized", "read_failed", err != nil)...)
		return
	}
	profiles := authority.PalaceProfilesConfigInput()
	if name, database := seam.RoutedAboutProfile(profiles); name != "" {
		log.Info("palace about role already routed; left as it is", "module", string(seam.ModulePalace), "receipt", true,
			"role", "about", "profile", name, "database", database)
		return
	}
	if held, err := databaseHoldingMemories(ctx, palace); err != nil || held != "" {
		cause := "palace_holds_memories"
		if err != nil {
			cause = "palace_read_failed"
		}
		log.Info("palace about role not set up", append(attrs, "receipt", true, "cause", cause, "holding_database", held,
			"effect", "the about role stays unrouted; the person can route it in Admin, Integrations, Palace bootstrap profiles")...)
		return
	}
	outcome, err := palace.EnsureAboutDatabase(ctx)
	if err != nil {
		log.Warn("palace about database not created", append(attrs, "cause", err.Error(), "effect", "the about role stays unrouted")...)
		return
	}
	next := append(seam.ClonePalaceProfiles(profiles), seam.SetupAboutProfile())
	snapshot, err := authority.Read(ctx)
	receipt := seam.ConfigApplyReceipt{}
	if err == nil {
		receipt, err = authority.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), Source: "palace-about-setup",
			ExpectedRevision: snapshot.Revision, Patch: seam.ConfigPatch{PalaceProfiles: &next}})
	}
	if err != nil || receipt.Outcome != "applied" {
		log.Warn("palace about role not routed", append(attrs, "database_outcome", outcome, "outcome", receipt.Outcome,
			"error_code", receipt.ErrorCode, "read_or_apply_failed", err != nil, "effect", "the about database exists unrouted")...)
		return
	}
	revision := snapshot.Revision
	if receipt.ResultingRevision != nil {
		revision = *receipt.ResultingRevision
	}
	log.Info("palace about role routed at setup", append(attrs, "receipt", true, "database_outcome", outcome,
		"config_revision", revision)...)
}

// databaseHoldingMemories names a database other than agents that holds a
// memory, or "" when none does: the Palace of a new profile holds only its seeded
// agents.
func databaseHoldingMemories(ctx context.Context, palace *palacestore.Store) (string, error) {
	databases, _, err := palace.Databases(ctx)
	if err != nil {
		return "", err
	}
	for _, database := range databases {
		if database.Name == palacestore.AgentsDatabase {
			continue
		}
		held, err := palace.DatabaseHoldsMemories(ctx, database.Name)
		if err != nil {
			return "", err
		}
		if held {
			return database.Name, nil
		}
	}
	return "", nil
}
