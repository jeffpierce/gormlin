package toolface

// families_recall_maintenance_test.go — W-native; no quarry provenance.
//
// docs/claude-code-palace-2d-result-2026-09-22.md records the two facts this file
// turns into assertions. The r79 witness observed tools/list serving exactly five
// families and wrote "no palace_recall" against it; the palace-recall refuter
// wrote that "2 of 3 required Wire-shape consumers don't exist at all — no
// internal/tools/palacerecall package, not on FamilyDeps", and the
// authority-maintenance refuter called the missing palace_maintenance family "the
// primary remaining gap".
//
// So: both names must be mountable, both must appear in the served listing beside
// the other five — SEVEN families, which is the number a witness leg now reads —
// and each must be reported unavailable rather than mounted when its one backing
// service is nil. Unlike palace_graph (ruling 23) and palace_index (coverage),
// neither of these families has a half that survives a nil service, so the
// unavailable report at bring-up is the observable state rather than a listing
// whose every action refuses.

import (
	"context"
	"sort"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/palacecrosslink"
	"github.com/jeffpierce/gormlin/internal/tools/palacegraph"
	"github.com/jeffpierce/gormlin/internal/tools/palaceindex"
	"github.com/jeffpierce/gormlin/internal/tools/palacemaintenance"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
	"github.com/jeffpierce/gormlin/internal/tools/palacerecall"
	"github.com/jeffpierce/gormlin/internal/tools/palacesemantic"
)

type stubRecall struct{}

func (stubRecall) RecallSingle(context.Context, seam.PalaceRecallSingleRequest) (seam.PalaceRecallPage, error) {
	return seam.PalaceRecallPage{}, nil
}

func (stubRecall) RecallMany(context.Context, seam.PalaceRecallManyRequest) (seam.PalaceRecallPage, error) {
	return seam.PalaceRecallPage{}, nil
}

type stubMaintenance struct{}

func (stubMaintenance) AuditPalace(context.Context,
	seam.PalaceMaintenanceAuditQuery) (seam.PalaceMaintenanceAudit, error) {
	return seam.PalaceMaintenanceAudit{}, nil
}

func (stubMaintenance) RepairPalace(context.Context,
	seam.PalaceMaintenanceRepairRequest) (seam.PalaceMaintenanceRepairReceipt, error) {
	return seam.PalaceMaintenanceRepairReceipt{}, nil
}

// allSevenFamilies is the set a face may name today, and the fully wired deps that
// mount every one of them.
func allSevenFamilies() ([]string, FamilyDeps) {
	return []string{
			palacememory.FamilyName, palacegraph.FamilyName, palacesemantic.FamilyName,
			palaceindex.FamilyName, palacecrosslink.FamilyName,
			palacerecall.FamilyName, palacemaintenance.FamilyName,
		}, FamilyDeps{
			Memory: &recordingMemory{}, GraphQuery: stubGraphReader{}, GraphMutation: stubGraphWriter{},
			GraphContext: stubFaceGraphContext{}, Semantic: stubSemantic{}, Index: stubIndex{},
			CrosslinkQuery: stubCrosslinkReader{}, CrosslinkMutation: stubCrosslinkWriter{},
			Recall: stubRecall{}, Maintenance: stubMaintenance{},
		}
}

// These seven must all be mountable names, in KnownFamilies' sorted order relative
// to each other. THE EXCLUSIVITY ASSERTION MOVED: it used to read "exactly these
// seven and no others", and the similarity/backup wiring step made that false by
// landing palace_similarity and palace_backup. The "exactly the whole set" check now
// lives in families_similarity_backup_test.go, over NINE names, so there is still one
// test that fails when a family appears or disappears — and it is beside the two
// names that changed rather than in this file, which is about recall and maintenance.
func TestKnownFamiliesIncludesTheSevenRecallEraFamilies(t *testing.T) {
	want, _ := allSevenFamilies()
	sort.Strings(want)
	known := make(map[string]bool)
	for _, name := range KnownFamilies() {
		known[name] = true
	}
	for _, name := range want {
		if !known[name] {
			t.Fatalf("%s is not a mountable family; KnownFamilies = %v", name, KnownFamilies())
		}
	}
}

// The listing leg: a face naming all seven serves seven tools, with palace_recall
// and palace_maintenance among them. This is the r79 leg-1 observation with the
// two names the witness recorded as missing.
func TestToolsListShowsSevenFamiliesIncludingRecallAndMaintenance(t *testing.T) {
	names, deps := allSevenFamilies()
	registry, mounted, unavailable := MountFamilies(names, deps)
	if len(mounted) != 7 || len(unavailable) != 0 {
		t.Fatalf("mounted = %v unavailable = %v, want all seven mounted", mounted, unavailable)
	}
	listed := make(map[string]bool)
	for _, definition := range registry.Definitions() {
		listed[definition.Name] = true
	}
	if len(listed) != 7 {
		t.Fatalf("tools/list would show %d families, want 7: %v", len(listed), listed)
	}
	for _, name := range names {
		if !listed[name] {
			t.Fatalf("tools/list would not show %s; listed = %v", name, listed)
		}
	}
}

// Each family's ONE service decides whether it mounts. A nil reports the family
// unavailable and mounts nothing, rather than serving a listing whose every action
// refuses at call time.
func TestRecallAndMaintenanceEachNeedTheirOneService(t *testing.T) {
	for _, family := range []string{palacerecall.FamilyName, palacemaintenance.FamilyName} {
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
	// And each mounts alone, without the other's service present, so neither
	// family's absence can withdraw the other.
	for family, deps := range map[string]FamilyDeps{
		palacerecall.FamilyName:      {Recall: stubRecall{}},
		palacemaintenance.FamilyName: {Maintenance: stubMaintenance{}},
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
