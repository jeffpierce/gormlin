package toolface

// families_citations_bootstrap_test.go — W-native; no quarry provenance.
//
// docs/claude-code-palace-2f-result-2026-09-22.md records the two facts this file
// turns into assertions. The palace-citations verdict: "Leaf projection code real and
// unit-tested, but **entirely unwired**: no tool family, no bridge route, no
// composition-root caller of `NewCitationsService`, no manifest rows — this round
// never touched citations at all." The palace-scoped-bootstrap verdict: "Leaf service
// sound in isolation (8/8 unit tests) but totally unexposed: no tool, no bridge
// route, no `palace.profiles` config field, no composition-root caller, no frontend
// consumer, 0/6 witness legs."
//
// So: both names must be mountable, both must appear in the served listing beside the
// other nine — ELEVEN families, which is the number a witness leg now reads — and each
// must be reported unavailable rather than mounted when its one backing service is
// nil. Neither family has a half that survives a nil (unlike palace_graph's ruling-23
// actions or palace_index's coverage): citations' four actions are one service method,
// and bootstrap has one action. So the unavailable report at bring-up is the
// observable state rather than a listing whose every action refuses.
//
// The "exactly this set" assertion lives here, over all eleven, because this step is
// what made the old "exactly nine" false; families_similarity_backup_test.go now
// checks membership only and says so, exactly as
// families_recall_maintenance_test.go did one step earlier.

import (
	"context"
	"sort"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/palacebackup"
	"github.com/jeffpierce/gormlin/internal/tools/palacebootstrap"
	"github.com/jeffpierce/gormlin/internal/tools/palacecitations"
	"github.com/jeffpierce/gormlin/internal/tools/palacecrosslink"
	"github.com/jeffpierce/gormlin/internal/tools/palacegraph"
	"github.com/jeffpierce/gormlin/internal/tools/palaceindex"
	"github.com/jeffpierce/gormlin/internal/tools/palacemaintenance"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
	"github.com/jeffpierce/gormlin/internal/tools/palacerecall"
	"github.com/jeffpierce/gormlin/internal/tools/palacesemantic"
	"github.com/jeffpierce/gormlin/internal/tools/palacesimilarity"
)

type stubCitations struct{}

func (stubCitations) QueryCitations(context.Context,
	seam.PalaceCitationsQuery) (seam.PalaceCitationsReply, error) {
	return seam.PalaceCitationsReply{}, nil
}

type stubBootstrap struct{}

func (stubBootstrap) Bootstrap(context.Context,
	seam.PalaceBootstrapRequest) (seam.PalaceBootstrapResponse, error) {
	return seam.PalaceBootstrapResponse{}, nil
}

// allElevenFamilies is the whole set a face may name today, and the fully wired deps
// that mount every one of them.
func allElevenFamilies() ([]string, FamilyDeps) {
	names, deps := allNineFamilies()
	deps.Citations, deps.Bootstrap = stubCitations{}, stubBootstrap{}
	return append(names, palacecitations.FamilyName, palacebootstrap.FamilyName), deps
}

// The exclusivity assertion: KnownFamilies is exactly these eleven, in sorted order,
// so a family that appears or disappears fails a check instead of surprising a witness
// reading tools/list.
func TestKnownFamiliesIsExactlyTheElevenPalaceFamilies(t *testing.T) {
	want := []string{
		palacebackup.FamilyName, palacebootstrap.FamilyName, palacecitations.FamilyName,
		palacecrosslink.FamilyName, palacegraph.FamilyName, palaceindex.FamilyName,
		palacemaintenance.FamilyName, palacememory.FamilyName, palacerecall.FamilyName,
		palacesemantic.FamilyName, palacesimilarity.FamilyName,
	}
	sort.Strings(want)
	got := KnownFamilies()
	if len(got) != len(want) {
		t.Fatalf("KnownFamilies = %v (%d), want the eleven %v", got, len(got), want)
	}
	for index, name := range want {
		if got[index] != name {
			t.Fatalf("KnownFamilies = %v, want %v", got, want)
		}
	}
}

// The listing leg: a face naming all eleven serves eleven tools, with
// palace_citations and palace_bootstrap among them. This is the same leg the
// nine-family test reads, with the two names the 2f verdicts recorded as having no
// consumer at all.
func TestToolsListShowsElevenFamiliesIncludingCitationsAndBootstrap(t *testing.T) {
	names, deps := allElevenFamilies()
	registry, mounted, unavailable := MountFamilies(names, deps)
	if len(mounted) != 11 || len(unavailable) != 0 {
		t.Fatalf("mounted = %v unavailable = %v, want all eleven mounted", mounted, unavailable)
	}
	listed := make(map[string]bool)
	for _, definition := range registry.Definitions() {
		listed[definition.Name] = true
	}
	if len(listed) != 11 {
		t.Fatalf("tools/list would show %d families, want 11: %v", len(listed), listed)
	}
	for _, name := range names {
		if !listed[name] {
			t.Fatalf("tools/list would not show %s; listed = %v", name, listed)
		}
	}
	// Every one of the eleven definitions must carry an advertised schema, because a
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
// refuses at call time — and for these two that matters more than tidiness. An
// operator or model who read an empty posting set from a mounted-but-unwired
// palace_citations would conclude nothing cites the memory, and an orientation with
// every arm empty from a mounted-but-unwired palace_bootstrap is exactly the "first
// session" conclusion that contract forbids drawing from a source that was never read.
func TestCitationsAndBootstrapEachNeedTheirOneService(t *testing.T) {
	for _, family := range []string{palacecitations.FamilyName, palacebootstrap.FamilyName} {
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
		palacecitations.FamilyName: {Citations: stubCitations{}},
		palacebootstrap.FamilyName: {Bootstrap: stubBootstrap{}},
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
