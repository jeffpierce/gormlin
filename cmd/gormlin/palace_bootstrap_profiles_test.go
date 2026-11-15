package main

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Historically admitted invalid desired profiles remain visible for repair.
// Even an uninitialized native catalog stays bound for a correcting live save.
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
			if bound := wiring.releaseProfiles != nil; !bound || wiring.profilesWired != row.bound {
				t.Fatalf("bound = %v, profiles wired = %v, want %v", bound, wiring.profilesWired, row.bound)
			}
			snapshot, err := authority.Read(ctx)
			if err != nil {
				t.Fatalf("configuration read failed: %v", err)
			}
			if desired := snapshot.PalaceProfileStatus.Desired; len(desired) != 1 || desired[0].Databases[0] != row.databases[0] {
				t.Fatalf("desired profiles = %+v, want the saved profile", desired)
			}
			if !row.bound && (len(snapshot.Config.PalaceProfiles) != 0 || snapshot.PalaceProfileStatus.NativeState != "unavailable") {
				t.Fatal("invalid desired profiles were exposed as native effective routing")
			}
		})
	}
}
