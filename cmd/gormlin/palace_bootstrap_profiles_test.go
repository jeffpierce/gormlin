package main

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A saved palace.profiles list the Palace catalog refuses (config admits ':' in a
// database name, the catalog does not) leaves the catalog without a registry.
// Binding a projection over it made every configuration read in the process fail.
func TestUnimportableProfileListLeavesConfigurationReadable(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	for name, row := range map[string]struct {
		databases []string
		bound     bool
	}{
		"refused by the catalog": {databases: []string{"c:work"}, bound: false},
		"imported":               {databases: []string{"work"}, bound: true},
	} {
		t.Run(name, func(t *testing.T) {
			store, err := palacestore.Open(ctx, t.TempDir(), "prime", log)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			cfg := config.Defaults()
			cfg.PalaceProfiles = []seam.PalaceProfile{{Name: "work", Databases: row.databases}}
			authority := config.NewAuthority(cfg, log)
			wiring := composePalaceBootstrap(store, authority, log)
			defer wiring.close()
			if bound := wiring.releaseProfiles != nil; bound != row.bound || wiring.profilesWired != row.bound {
				t.Fatalf("bound = %v, profiles wired = %v, want %v", bound, wiring.profilesWired, row.bound)
			}
			snapshot, err := authority.Read(ctx)
			if err != nil {
				t.Fatalf("configuration read failed: %v", err)
			}
			if len(snapshot.Config.PalaceProfiles) != 1 || snapshot.Config.PalaceProfiles[0].Databases[0] != row.databases[0] {
				t.Fatalf("profiles = %+v, want the one saved profile", snapshot.Config.PalaceProfiles)
			}
		})
	}
}
