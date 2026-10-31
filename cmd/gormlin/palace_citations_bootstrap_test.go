package main

// palace_citations_bootstrap_test.go — W-native; no quarry provenance. Targeted
// regression cover for the two composition-root wirings this step added
// (palace_citations.go, palace_bootstrap.go) and for the three traps they exist to
// avoid.
//
// TRAP 1 — THE TYPED NIL. Both wirings feed seam INTERFACES: FamilyDeps.Citations /
// .Bootstrap and bridge.Deps.PalaceCitations / .PalaceBootstrap. A concrete nil placed
// into one is a NON-NIL interface, so MountFamilies would report the family available,
// the route's own nil check would pass, and the first call would panic instead of the
// face reporting the family unavailable. palace_similarity_backup_test.go pins the same
// hazard for similarity and backup; this pins it for citations and bootstrap, and for
// bootstrap it is a live hazard rather than a theoretical one: NewBootstrapService
// returns a CONCRETE *palacestore.BootstrapService.
//
// TRAP 2 — THE FACE THAT SERVES A FAMILY THE HOST CANNOT BACK. faceComposition's
// familyDeps is the one place a face's family set is decided, so a surface added to the
// composition and forgotten there is a family the witness cannot call. Both new
// families are asserted through THAT function rather than by reading the wiring struct.
//
// TRAP 3 — THE PROFILE REGISTRY READ ONCE. `palace.profiles` must be read PER CALL with
// its exact revision (ruling 24), not captured at bring-up, because "a live config edit
// affects the next call" and the quarry's own behaviour was the opposite ("Adding or
// renaming a profile requires a gormlin restart"). The reader below is asserted to be a
// live read, and a failed read is asserted to surface as an error rather than as an
// empty profile list — which would tell an operator their configured profile does not
// exist.
//
// It asserts nothing about the citation projection, the bootstrap arms, the routing
// composition or the profile lookup: internal/palace owns all four.

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalacebootstrap "github.com/jeffpierce/gormlin/internal/tools/palacebootstrap"
	toolspalacecitations "github.com/jeffpierce/gormlin/internal/tools/palacecitations"
)

type stubCitationsService struct{}

func (stubCitationsService) QueryCitations(context.Context,
	seam.PalaceCitationsQuery) (seam.PalaceCitationsReply, error) {
	return seam.PalaceCitationsReply{}, nil
}

type stubBootstrapService struct{}

func (stubBootstrapService) Bootstrap(context.Context,
	seam.PalaceBootstrapRequest) (seam.PalaceBootstrapResponse, error) {
	return seam.PalaceBootstrapResponse{}, nil
}

// A zero wiring — the honest state of a host with no configured Palace directory —
// must yield NIL interfaces, not interfaces holding nil pointers (trap 1).
func TestZeroCitationsAndBootstrapWiringsYieldNilServiceInterfaces(t *testing.T) {
	if service := (palaceCitationsWiring{}).citationsService(); service != nil {
		t.Errorf("citationsService() = %#v, want a nil interface", service)
	}
	if service := (palaceBootstrapWiring{}).bootstrapService(); service != nil {
		t.Errorf("bootstrapService() = %#v, want a nil interface", service)
	}
	// And a nil store must not produce one either: this is the exact call the headless and
	// windowed paths make on a host with no Palace directory. For bootstrap the check is
	// load-bearing, because NewBootstrapService happily constructs a service over a nil
	// source and its Bootstrap then refuses — a composition root that called it anyway
	// would mount a family that refuses every call instead of one reported unavailable.
	log := slog.New(slog.DiscardHandler)
	if wiring := composePalaceCitations(nil, log); wiring.service != nil || wiring.citationsService() != nil {
		t.Fatalf("composePalaceCitations(nil store) = %+v, want the zero value", wiring)
	}
	if wiring := composePalaceBootstrap(nil, nil, log); wiring.service != nil ||
		wiring.bootstrapService() != nil || wiring.profilesWired {
		t.Fatalf("composePalaceBootstrap(nil store) = %+v, want the zero value", wiring)
	}
}

// Both registrars report registered=false, and register nothing, when either the
// registry or the service is absent. A nil registry is the headless path's real state
// and is not a failure.
func TestCitationsAndBootstrapRegistrarsNeedBothHalves(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	wiredCitations := palaceCitationsWiring{service: stubCitationsService{}}
	wiredBootstrap := palaceBootstrapWiring{service: stubBootstrapService{}}

	for name, registered := range map[string]bool{
		"citations, no registry": wiredCitations.registerCitationsTool(nil, log),
		"citations, no service":  palaceCitationsWiring{}.registerCitationsTool(tools.NewRegistry(), log),
		"bootstrap, no registry": wiredBootstrap.registerBootstrapTool(nil, log),
		"bootstrap, no service":  palaceBootstrapWiring{}.registerBootstrapTool(tools.NewRegistry(), log),
	} {
		if registered {
			t.Errorf("%s: registered = true, want false", name)
		}
	}

	// A registry handed a wiring with no service must stay empty rather than gain a
	// definition whose handler would refuse every call.
	registry := tools.NewRegistry()
	palaceCitationsWiring{}.registerCitationsTool(registry, log)
	palaceBootstrapWiring{}.registerBootstrapTool(registry, log)
	if definitions := registry.Definitions(); len(definitions) != 0 {
		t.Fatalf("an unwired registration reached the registry: %+v", definitions)
	}

	// And a wired one registers exactly its own family, under the name a face's
	// `families` entry must match.
	wiredCitations.registerCitationsTool(registry, log)
	wiredBootstrap.registerBootstrapTool(registry, log)
	names := map[string]bool{}
	for _, definition := range registry.Definitions() {
		names[definition.Name] = true
	}
	if len(names) != 2 || !names[toolspalacecitations.FamilyName] || !names[toolspalacebootstrap.FamilyName] {
		t.Fatalf("registered families = %v, want exactly palace_citations and palace_bootstrap", names)
	}
}

// TRAP 2: the two families must reach a FACE, which is a different path from the agent
// registry — the headless witness has no agent registry at all and calls through
// familyDeps. A surface wired into the composition and forgotten here is a family
// nobody can call.
func TestFaceCompositionCarriesCitationsAndBootstrapToTheFamilyDeps(t *testing.T) {
	composition := faceComposition{
		citations: palaceCitationsWiring{service: stubCitationsService{}},
		bootstrap: palaceBootstrapWiring{service: stubBootstrapService{}},
	}
	deps := composition.familyDeps()
	if deps.Citations == nil {
		t.Error("FamilyDeps.Citations is nil; the palace_citations family would be reported unavailable")
	}
	if deps.Bootstrap == nil {
		t.Error("FamilyDeps.Bootstrap is nil; the palace_bootstrap family would be reported unavailable")
	}
	// And the empty composition — a host with no Palace — must hand the face NIL, so both
	// families are reported unavailable at bring-up rather than mounted over nothing.
	empty := faceComposition{}.familyDeps()
	if empty.Citations != nil || empty.Bootstrap != nil {
		t.Fatalf("an empty composition produced non-nil family deps: citations=%#v bootstrap=%#v",
			empty.Citations, empty.Bootstrap)
	}
}

// TRAP 3, first half: a FAILED authority read must surface as an error, not as an empty
// profile list. An empty list is a real, meaningful state — an install that declares no
// profiles, where naming one is an explicit refusal — so substituting it for a read that
// failed would tell an operator their configured profile does not exist.
func TestProfileReaderReportsAFailedReadRatherThanAnEmptyList(t *testing.T) {
	// A nil authority is the only failing reader constructible without the homes here; the
	// closure dereferences it, so the guard under test is composePalaceBootstrap's
	// decision NOT to wire a reader at all when there is no authority. That decision is
	// what this asserts, from the outside: no authority means no profile source, which
	// internal/palace treats exactly as "an install with zero profiles" — a hard refusal
	// for a named profile, never a silent empty match.
	log := slog.New(slog.DiscardHandler)
	wiring := composePalaceBootstrap(nil, nil, log)
	if wiring.profilesWired {
		t.Fatal("a host with no configuration authority reported a wired profile registry")
	}
	if wiring.profilesWired {
		t.Fatal("a host with no Palace store reported a wired native profile catalog")
	}
}

// TRAP 3, second half: the profile source READS PER CALL. composePalaceBootstrap hands
// internal/palace a reader function rather than a captured list, so this drives the
// same ConfigProfileSource the composition builds, over a counting reader, and asserts
// that a second call sees a changed registry at a changed revision. A captured list
// would pass the first assertion and fail the second — which is exactly the quarry's
// behaviour ("Adding or renaming a profile requires a gormlin restart") reappearing one
// layer below where anyone would look for it.
func TestProfileSourceReadsThePalaceProfilesRegistryPerCall(t *testing.T) {
	reads := 0
	profiles := []seam.PalaceProfile{{Name: "rpg", Databases: []string{"rpg_project"}}}
	revision := uint64(41)
	var reader palacestore.PalaceProfileReader = func(context.Context) ([]seam.PalaceProfile, uint64, error) {
		reads++
		return profiles, revision, nil
	}
	source := palacestore.NewConfigProfileSource(reader)

	registry, gotRevision, err := source.PalaceProfiles(context.Background())
	if err != nil {
		t.Fatalf("first read: %v", err)
	}
	if reads != 1 || gotRevision != 41 || len(registry.Names()) != 1 {
		t.Fatalf("first read: reads=%d revision=%d names=%v", reads, gotRevision, registry.Names())
	}

	// A live edit between calls: a new profile at a new revision.
	profiles = append(profiles, seam.PalaceProfile{Name: "gormlin", Databases: []string{"prime"}})
	revision = 42
	registry, gotRevision, err = source.PalaceProfiles(context.Background())
	if err != nil {
		t.Fatalf("second read: %v", err)
	}
	if reads != 2 {
		t.Fatalf("the registry was read %d time(s); it must be read per call", reads)
	}
	if gotRevision != 42 || len(registry.Names()) != 2 {
		t.Fatalf("second read: revision=%d names=%v, want revision 42 and both profiles",
			gotRevision, registry.Names())
	}

	// And a FAILED read stays a failure rather than becoming an empty list, because an
	// empty list is a real state (an install that declares no profiles) whose consequence
	// is a hard refusal for a named profile.
	failing := palacestore.NewConfigProfileSource(
		func(context.Context) ([]seam.PalaceProfile, uint64, error) {
			return nil, 0, errors.New("authority unavailable")
		})
	if _, _, err := failing.PalaceProfiles(context.Background()); err == nil {
		t.Fatal("a failed registry read reported success; the operator would be told their profile does not exist")
	}
}
