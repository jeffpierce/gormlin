package toolface

// families_similarity_backup_test.go — W-native; no quarry provenance.
//
// docs/claude-code-palace-2e-result-2026-09-22.md records the two facts this file
// turns into assertions. The palace-similarity verdict: "Wire-shape/Consumer sections
// wholly unimplemented (no bridge, no tool family, no composition-root
// construction)". The palace-authority-maintenance verdict: "palace.backup **is**
// implemented (1859 lines) but has zero runtime consumer". The r80 witness observed
// tools/list serving exactly seven families.
//
// So: both names must be mountable, both must appear in the served listing beside the
// other seven — NINE families, which is the number a witness leg now reads — and each
// must be reported unavailable rather than mounted when its one backing service is
// nil. Neither family has a half that survives a nil service (unlike palace_graph's
// ruling-23 actions or palace_index's coverage), so the unavailable report at
// bring-up is the observable state rather than a listing whose every action refuses.
//
// THE EXCLUSIVITY ASSERTION MOVED AGAIN, for the same reason and in the same shape
// it moved out of families_recall_maintenance_test.go: it used to read "exactly these
// nine and no others", and the citations/bootstrap wiring step made that false by
// landing palace_citations and palace_bootstrap. The "exactly the whole set" check now
// lives in families_citations_bootstrap_test.go, over ELEVEN names, so there is still
// exactly one test that fails when a family appears or disappears — and it is beside
// the two names that changed rather than in this file, which is about similarity and
// backup. This file keeps the membership assertion for its own two names, and
// allNineFamilies below stays because the eleven-name helper builds on it.

import (
	"context"
	"sort"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/palacebackup"
	"github.com/jeffpierce/gormlin/internal/tools/palacecrosslink"
	"github.com/jeffpierce/gormlin/internal/tools/palacegraph"
	"github.com/jeffpierce/gormlin/internal/tools/palaceindex"
	"github.com/jeffpierce/gormlin/internal/tools/palacemaintenance"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
	"github.com/jeffpierce/gormlin/internal/tools/palacerecall"
	"github.com/jeffpierce/gormlin/internal/tools/palacesemantic"
	"github.com/jeffpierce/gormlin/internal/tools/palacesimilarity"
)

type stubSimilarity struct{}

func (stubSimilarity) SimilarityNeighbors(context.Context,
	seam.PalaceSimilarityNeighborsRequest) (seam.PalaceSimilarityNeighborsReply, error) {
	return seam.PalaceSimilarityNeighborsReply{}, nil
}

func (stubSimilarity) SimilarityStats(context.Context,
	seam.PalaceSimilarityStatsRequest) (seam.PalaceSimilarityStatsReply, error) {
	return seam.PalaceSimilarityStatsReply{}, nil
}

type stubBackup struct{}

func (stubBackup) Backup(context.Context, seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	return seam.PalaceBackupReceipt{}, nil
}

func (stubBackup) Restore(context.Context, seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	return seam.PalaceBackupReceipt{}, nil
}

func (stubBackup) Rehearse(context.Context, seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	return seam.PalaceBackupReceipt{}, nil
}

func (stubBackup) ListBackups(context.Context, seam.PalaceBackupListQuery) (seam.PalaceBackupListResult, error) {
	return seam.PalaceBackupListResult{}, nil
}

func (stubBackup) VerifyBackup(context.Context, seam.PalaceBackupVerifyQuery) (seam.PalaceBackupVerifyResult, error) {
	return seam.PalaceBackupVerifyResult{}, nil
}

// allNineFamilies is the whole set a face may name today, and the fully wired deps
// that mount every one of them.
func allNineFamilies() ([]string, FamilyDeps) {
	names, deps := allSevenFamilies()
	deps.Similarity, deps.Backup = stubSimilarity{}, stubBackup{}
	return append(names, palacesimilarity.FamilyName, palacebackup.FamilyName), deps
}

// These nine must all be mountable names. The exclusivity half of this assertion
// lives in families_citations_bootstrap_test.go now, over eleven; see the header.
func TestKnownFamiliesIncludesTheNineSimilarityEraFamilies(t *testing.T) {
	want := []string{
		palacebackup.FamilyName, palacecrosslink.FamilyName, palacegraph.FamilyName,
		palaceindex.FamilyName, palacemaintenance.FamilyName, palacememory.FamilyName,
		palacerecall.FamilyName, palacesemantic.FamilyName, palacesimilarity.FamilyName,
	}
	sort.Strings(want)
	known := make(map[string]bool)
	for _, name := range KnownFamilies() {
		known[name] = true
	}
	for _, name := range want {
		if !known[name] {
			t.Errorf("KnownFamilies does not include %s; got %v", name, KnownFamilies())
		}
	}
}

// The listing leg: a face naming all nine serves nine tools, with palace_similarity
// and palace_backup among them. This is the r80 leg-1 observation with the two names
// the 2e verdicts recorded as having no consumer at all.
func TestToolsListShowsNineFamiliesIncludingSimilarityAndBackup(t *testing.T) {
	names, deps := allNineFamilies()
	registry, mounted, unavailable := MountFamilies(names, deps)
	if len(mounted) != 9 || len(unavailable) != 0 {
		t.Fatalf("mounted = %v unavailable = %v, want all nine mounted", mounted, unavailable)
	}
	listed := make(map[string]bool)
	for _, definition := range registry.Definitions() {
		listed[definition.Name] = true
	}
	if len(listed) != 9 {
		t.Fatalf("tools/list would show %d families, want 9: %v", len(listed), listed)
	}
	for _, name := range names {
		if !listed[name] {
			t.Fatalf("tools/list would not show %s; listed = %v", name, listed)
		}
	}
	// Every one of the nine definitions must carry an advertised schema, because a
	// family whose InputSchema is absent or unparseable is DROPPED from tools/list by
	// the server (tools_list.go logs "tool dropped from tools/list"), which would
	// leave a mounted family invisible to the very caller this test says can see it.
	for _, definition := range registry.Definitions() {
		if len(definition.InputSchema) == 0 {
			t.Errorf("%s advertises no input schema; tools/list would drop it", definition.Name)
		}
		if definition.Description == "" {
			t.Errorf("%s advertises no description", definition.Name)
		}
	}
}

// Each family's ONE service decides whether it mounts. A nil reports the family
// unavailable and mounts nothing, rather than serving a listing whose every action
// refuses at call time — and for palace_backup that matters more than tidiness: an
// operator who read an empty `list` from a mounted-but-unwired family would believe a
// recovery path exists that does not.
func TestSimilarityAndBackupEachNeedTheirOneService(t *testing.T) {
	for _, family := range []string{palacesimilarity.FamilyName, palacebackup.FamilyName} {
		registry, mounted, unavailable := MountFamilies([]string{family}, FamilyDeps{})
		if len(mounted) != 0 {
			t.Errorf("%s: mounted = %v with no service, want none", family, mounted)
		}
		if len(unavailable) != 1 || unavailable[0] != family {
			t.Errorf("%s: unavailable = %v, want the family reported once", family, unavailable)
		}
		if registry != nil && len(registry.Definitions()) != 0 {
			t.Errorf("%s: an unmounted family reached the registry: %+v", family, registry.Definitions())
		}
	}
	// And each mounts alone, without the other's service present, so neither family's
	// absence can withdraw the other.
	for family, deps := range map[string]FamilyDeps{
		palacesimilarity.FamilyName: {Similarity: stubSimilarity{}},
		palacebackup.FamilyName:     {Backup: stubBackup{}},
	} {
		registry, mounted, unavailable := MountFamilies([]string{family}, deps)
		if len(mounted) != 1 || mounted[0] != family || len(unavailable) != 0 {
			t.Fatalf("%s: mounted = %v unavailable = %v, want exactly [%s]",
				family, mounted, unavailable, family)
		}
		definitions := registry.Definitions()
		if len(definitions) != 1 || definitions[0].Name != family {
			t.Fatalf("%s: tools/list would show %+v", family, definitions)
		}
	}
}
