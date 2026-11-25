package main

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A turn accepted before a settings save still gets its skill catalog, read
// from the live settings, and the moved revision is logged. Before, any save
// after acceptance made the catalog read fail and the turn ran without skills.
func TestSkillCatalogAfterSettingsSaveUsesLiveSettings(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	seed := config.Defaults().WithDataRoot(root)
	seed.BootstrapConfigPath = filepath.Join(root, "gormlin.json")
	authority, err := config.OpenAuthorityWithOptions(ctx, h, seed, config.InitialSeedOptions{FreshEmptyProviders: true}, log)
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close()
	accepted := authority.Current().Revision

	skillRoot := filepath.Join(root, "my-skills")
	if err := os.MkdirAll(filepath.Join(skillRoot, "late-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: late-skill\ndescription: Saved after the turn was accepted.\n---\n# late-skill\n"
	if err := os.WriteFile(filepath.Join(skillRoot, "late-skill", "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	dirs := []string{skillRoot}
	receipt, err := authority.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), Source: "admin",
		Patch: seam.ConfigPatch{SkillsDirectories: &dirs}})
	if err != nil {
		t.Fatal(err)
	}
	if authority.Current().Revision == accepted {
		t.Fatalf("the save did not move the revision (receipt %+v)", receipt)
	}

	catalog, err := skillCatalogReader(authority)(ctx, seam.ConfigRevisionInt(int64(accepted)))
	if err != nil || catalog == nil {
		t.Fatalf("turn accepted at revision %d lost its skill catalog: %v", accepted, err)
	}
	names := map[string]bool{}
	for _, skill := range catalog.Skills {
		names[skill.Name] = true
	}
	if !names["late-skill"] || !names["palace"] {
		t.Fatalf("catalog is missing the live configured or bundled skills: %v", names)
	}
	if !strings.Contains(logs.String(), `"operation":"skill_catalog"`) || !strings.Contains(logs.String(), `"observed_revision":`+strconv.FormatUint(accepted, 10)) {
		t.Fatalf("the moved revision was not logged:\n%s", logs.String())
	}
}
