package main

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// aboutBoot is one start of a profile: its configuration, its Palace with the
// seeded agents, and the composition step that writes the profile catalog.
type aboutBoot struct {
	homes     *homes.Homes
	authority *config.Authority
	palace    *palacestore.Store
	wiring    palaceBootstrapWiring
}

func openPalace(t *testing.T, root string, log *slog.Logger) *palacestore.Store {
	t.Helper()
	store, err := palacestore.Open(context.Background(), filepath.Join(root, "memory"), "gormlin", log)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

// startProfile opens root as the windowed start does; compose=false stops before
// the profile catalog step, as a start of a build without it would.
func startProfile(t *testing.T, root string, seed []seam.PalaceProfile, log *slog.Logger, compose bool) aboutBoot {
	t.Helper()
	ctx := context.Background()
	h, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults().WithDataRoot(root)
	cfg.BootstrapConfigPath, cfg.PalaceProfiles = filepath.Join(root, "gormlin.json"), seed
	authority, err := config.OpenAuthorityWithOptions(ctx, h, cfg, config.InitialSeedOptions{FreshEmptyProviders: true}, log)
	if err != nil {
		t.Fatal(err)
	}
	boot := aboutBoot{homes: h, authority: authority, palace: openPalace(t, root, log)}
	if err := boot.palace.EnsureAgentsDatabase(ctx); err != nil {
		t.Fatal(err)
	}
	ensureStandingAgentEntries(ctx, boot.palace, log)
	if compose {
		boot.wiring = composePalaceBootstrap(boot.palace, authority, log)
	}
	return boot
}

func (b aboutBoot) stop() {
	b.wiring.close()
	b.palace.Close()
	b.authority.Close()
	_ = b.homes.Close()
}

func (b aboutBoot) state(t *testing.T) (bool, []seam.PalaceProfile) {
	t.Helper()
	databases, _, err := b.palace.Databases(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	about := false
	for _, database := range databases {
		about = about || database.Name == seam.PalaceAboutDatabase
	}
	profiles, _, _, err := b.palace.ReadPalaceProfiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return about, profiles
}

func saveNote(t *testing.T, store *palacestore.Store, database string) {
	t.Helper()
	if _, err := store.MutateMemory(context.Background(), seam.PalaceMemoryMutation{CommandID: "note-" + database, Database: database,
		Action: "save", Memory: seam.PalaceMemory{MemoryType: "note", Subject: "an earlier note", Content: "n"}}); err != nil {
		t.Fatal(err)
	}
}

// A new profile has the about database routed before setup's first screen; it
// stays routed when setup completes and across restarts, the agent's bootstrap
// routes it, and the agent is told where notes about the person go.
func TestNewProfileGetsTheAboutDatabaseRouted(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	boot := startProfile(t, root, nil, log, true)
	about, profiles := boot.state(t)
	if !about || len(profiles) != 1 || seam.PalaceProfilesChanged(profiles, []seam.PalaceProfile{seam.SetupAboutProfile()}) {
		t.Fatalf("new profile: about=%v profiles=%+v, want the about database and the setup profile", about, profiles)
	}
	if saved := boot.authority.PalaceProfilesConfigInput(); seam.PalaceProfilesChanged(saved, profiles) {
		t.Fatalf("saved list %+v differs from the native catalog %+v", saved, profiles)
	}
	if !strings.Contains(logs.String(), `"msg":"palace about role routed at setup"`) ||
		!strings.Contains(logs.String(), `"role":"about","profile":"setup","database":"about"`) {
		t.Fatalf("no setup receipt naming database, role and profile:\n%s", logs.String())
	}
	resolver := boot.wiring.bootstrapService().(interface {
		ResolveBootstrapScope(context.Context, seam.PalaceBootstrapRequest) (seam.PalaceBootstrapScope, error)
	})
	personal := seam.AgentPersonalDatabaseName(seam.StandingAgentID)
	if scope, err := resolver.ResolveBootstrapScope(ctx, seam.PalaceBootstrapRequest{Scope: &seam.PalaceBootstrapScope{Personal: personal}}); err != nil || scope.About != "about" {
		t.Fatalf("first conversation's route: about=%q err=%v", scope.About, err)
	}
	completeSetup(t, boot.authority, "Zoë")
	view, err := boot.authority.ReadConfig(ctx)
	if err != nil || view.General.AboutDatabase != "about" || !view.PalaceProfileStatus.DesiredMatchesEffective {
		t.Fatalf("after setup: about_database=%q matches=%v err=%v", view.General.AboutDatabase, view.PalaceProfileStatus.DesiredMatchesEffective, err)
	}
	boot.authority.SetStandingAgentEntries(boot.palace)
	agent, err := boot.authority.ResolveStandingAgent(ctx, seam.ConfigRevision{}, seam.StandingAgentID)
	if err != nil || agent == nil || !strings.HasSuffix(agent.EffectiveInstructions(),
		"\n\nPerson:\nThe person you work with asks to be called Zoë. Keep notes about them in the Palace database for the about role.") {
		t.Fatalf("identity text: %v %v", agent, err)
	}
	t.Logf("assembled instructions for a named person:\n%s", agent.EffectiveInstructions())
	boot.stop()

	logs.Reset()
	again := startProfile(t, root, nil, log, true)
	defer again.stop()
	if _, after := again.state(t); seam.PalaceProfilesChanged(after, profiles) || strings.Contains(logs.String(), "palace about role") {
		t.Fatalf("restart changed the catalog or set up again: %+v\n%s", after, logs.String())
	}
}

func completeSetup(t *testing.T, authority *config.Authority, name string) {
	t.Helper()
	view, err := authority.ReadConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	done := seam.OnboardingPreference("completed")
	receipt, err := authority.ApplyConfig(context.Background(), seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), Source: "test",
		ExpectedRevision: view.Revision, Patch: seam.ConfigPatch{General: &seam.GeneralPatch{Onboarding: &done, PersonName: &name}}})
	if err != nil || receipt.Outcome != "applied" {
		t.Fatalf("complete setup: %+v %v", receipt, err)
	}
}

// An existing profile, with no about role or with one routed elsewhere, is left
// exactly as it is after a restart, after Admin reads it, and after setup is
// completed again from Admin.
func TestExistingProfileIsNeverGivenTheAboutDatabase(t *testing.T) {
	for name, existing := range map[string][]seam.PalaceProfile{
		"no about role":          {},
		"about routed elsewhere": {{Name: "rpg", Databases: []string{"notes"}, Roles: &seam.PalaceBootstrapScope{About: "notes"}}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, root := context.Background(), t.TempDir()
			var logs bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&logs, nil))
			before := startProfile(t, root, existing, log, false)
			if _, err := before.palace.InitializePalaceProfiles(ctx, existing); err != nil {
				t.Fatal(err)
			}
			before.stop()

			boot := startProfile(t, root, existing, log, true)
			defer boot.stop()
			if _, err := boot.authority.ReadConfig(ctx); err != nil {
				t.Fatal(err)
			}
			completeSetup(t, boot.authority, "Sam")
			about, profiles := boot.state(t)
			view, _ := boot.authority.ReadConfig(ctx)
			if about || seam.PalaceProfilesChanged(profiles, existing) || view.General.AboutDatabase != "" || strings.Contains(logs.String(), "palace about role") {
				t.Fatalf("existing profile touched: about=%v profiles=%+v about_database=%q\n%s", about, profiles, view.General.AboutDatabase, logs.String())
			}
		})
	}
}

// A new profile whose own settings already route the about role is left as it is
// and says so.
func TestNewProfileWithAboutAlreadyRoutedIsLeft(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	routed := []seam.PalaceProfile{{Name: "rpg", Databases: []string{"notes"}, Roles: &seam.PalaceBootstrapScope{About: "notes"}}}
	boot := startProfile(t, t.TempDir(), routed, log, true)
	defer boot.stop()
	about, profiles := boot.state(t)
	if about || seam.PalaceProfilesChanged(profiles, routed) {
		t.Fatalf("about=%v profiles=%+v, want only the profile it came with", about, profiles)
	}
	if !strings.Contains(logs.String(), `"msg":"palace about role already routed; left as it is"`) || !strings.Contains(logs.String(), `"profile":"rpg","database":"notes"`) {
		t.Fatalf("no receipt for the about role already routed:\n%s", logs.String())
	}
}

// A new profile whose Palace already holds an about database: an empty one is
// routed (there is nothing in it to adopt); one with memories is someone's data
// and is neither routed nor changed.
func TestNewProfileWithAnAboutDatabaseAlreadyThere(t *testing.T) {
	for name, held := range map[string]bool{"empty": false, "holding memories": true} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			var logs bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&logs, nil))
			prior := openPalace(t, root, log)
			if _, err := prior.CreateDatabase(context.Background(), seam.PalaceDatabaseCreate{CommandID: "prior-about", Name: "about"}); err != nil {
				t.Fatal(err)
			}
			if held {
				saveNote(t, prior, "about")
			}
			prior.Close()

			boot := startProfile(t, root, nil, log, true)
			defer boot.stop()
			_, profiles := boot.state(t)
			if routed := seam.SetupAboutDatabase(profiles) == "about"; routed == held {
				t.Fatalf("routed=%v for an about database holding memories=%v:\n%s", routed, held, logs.String())
			}
			want := `"database_outcome":"existing_empty"`
			if held {
				want = `"cause":"palace_holds_memories","holding_database":"about"`
				if still, err := boot.palace.DatabaseHoldsMemories(context.Background(), "about"); err != nil || !still {
					t.Fatalf("the existing about database changed: %v %v", still, err)
				}
			}
			if !strings.Contains(logs.String(), want) {
				t.Fatalf("receipt lacks %s:\n%s", want, logs.String())
			}
		})
	}
}
