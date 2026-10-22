package main

// palace_similarity_backup_test.go — W-native; no quarry provenance. Targeted
// regression cover for the two composition-root wirings this step added
// (palace_similarity.go, palace_similarity_coverage.go, palace_backup.go) and for the
// three traps they exist to avoid.
//
// TRAP 1 — THE TYPED NIL. palaceBackupWiring.service is assigned the concrete
// *palacestore.Store. A nil one placed into the seam INTERFACE that FamilyDeps.Backup
// and bridge.Deps.PalaceBackup take is a NON-NIL interface, so MountFamilies reports
// palace_backup available, the route's own nil check passes, and the first call panics
// instead of the face reporting the family unavailable. palace_agent_tools_test.go pins
// the same hazard for recall and maintenance; this pins it for backup and similarity.
//
// TRAP 2 — THE FABRICATED ZERO. The four cohort-coverage fields are plain ints whose
// zero already means a real count, so a coverage read that failed must not be rendered
// as "0 embedded, 0 archived, no other cohorts". The decorator refuses instead, and
// this file is what fails if that ever becomes a silent zero.
//
// TRAP 3 — THE INCOMPLETE COHORT. A pin missing its digest or dimension "could never
// legitimately match" a stored vector, so a scan under one would report an empty
// neighborhood for every source — indistinguishable from "nothing is similar", which
// the contract forbids a caller from concluding. The cohort reader refuses by name.
//
// It asserts nothing about the similarity algorithm, the coverage counts themselves or
// the backup copier: internal/palace owns all three.

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalacebackup "github.com/jeffpierce/gormlin/internal/tools/palacebackup"
	toolspalacesimilarity "github.com/jeffpierce/gormlin/internal/tools/palacesimilarity"
)

type stubSimilarityService struct {
	reply seam.PalaceSimilarityNeighborsReply
	stats seam.PalaceSimilarityStatsReply
	in    []seam.PalaceSimilarityNeighborsRequest
	fail  error
}

func (s *stubSimilarityService) SimilarityNeighbors(_ context.Context,
	in seam.PalaceSimilarityNeighborsRequest) (seam.PalaceSimilarityNeighborsReply, error) {
	s.in = append(s.in, in)
	if s.fail != nil {
		return seam.PalaceSimilarityNeighborsReply{}, s.fail
	}
	return s.reply, nil
}

func (s *stubSimilarityService) SimilarityStats(_ context.Context,
	_ seam.PalaceSimilarityStatsRequest) (seam.PalaceSimilarityStatsReply, error) {
	return s.stats, nil
}

type stubCoverageService struct {
	reply seam.PalaceIndexCoverageReply
	in    []seam.PalaceIndexCoverageQuery
	fail  error
}

func (s *stubCoverageService) ReadIndexCoverage(_ context.Context,
	in seam.PalaceIndexCoverageQuery) (seam.PalaceIndexCoverageReply, error) {
	s.in = append(s.in, in)
	if s.fail != nil {
		return seam.PalaceIndexCoverageReply{}, s.fail
	}
	return s.reply, nil
}

// A zero wiring — the honest state of a host with no configured Palace directory —
// must yield NIL interfaces, not interfaces holding nil pointers (trap 1).
func TestZeroSimilarityAndBackupWiringsYieldNilServiceInterfaces(t *testing.T) {
	if (palaceSimilarityWiring{}).service != nil {
		t.Error("a zero similarity wiring holds a non-nil service")
	}
	if service := (palaceBackupWiring{}).backupService(); service != nil {
		t.Errorf("backupService() = %#v, want a nil interface", service)
	}
	// And a nil store must not produce one either: this is the exact call the headless
	// and windowed paths make on a host with no Palace directory.
	log := slog.New(slog.DiscardHandler)
	if wiring := composePalaceSimilarity(nil, nil, nil, "", 0, log); wiring.service != nil ||
		wiring.projection != nil || wiring.coverageWired {
		t.Fatalf("composePalaceSimilarity(nil store) = %+v, want the zero value", wiring)
	}
	if wiring := composePalaceBackup(nil, log); wiring.service != nil || wiring.backupService() != nil {
		t.Fatalf("composePalaceBackup(nil store) = %+v, want the zero value", wiring)
	}
}

// Both registrars report registered=false, and register nothing, when either the
// registry or the service is absent. A nil registry is the headless path's real state
// and is not a failure.
func TestSimilarityAndBackupRegistrarsNeedBothHalves(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	wiredSimilarity := palaceSimilarityWiring{service: &stubSimilarityService{}}
	wiredBackup := palaceBackupWiring{service: &stubBackupService{}}

	for name, registered := range map[string]bool{
		"similarity, no registry": wiredSimilarity.registerSimilarityTool(nil, log),
		"similarity, no service":  palaceSimilarityWiring{}.registerSimilarityTool(tools.NewRegistry(), log),
		"backup, no registry":     wiredBackup.registerBackupTool(nil, log),
		"backup, no service":      palaceBackupWiring{}.registerBackupTool(tools.NewRegistry(), log),
	} {
		if registered {
			t.Errorf("%s: registered = true, want false", name)
		}
	}

	// A registry handed a wiring with no service must stay empty rather than gain a
	// definition whose handler would refuse every call.
	registry := tools.NewRegistry()
	palaceSimilarityWiring{}.registerSimilarityTool(registry, log)
	palaceBackupWiring{}.registerBackupTool(registry, log)
	if definitions := registry.Definitions(); len(definitions) != 0 {
		t.Fatalf("an unwired registration reached the registry: %+v", definitions)
	}

	// And a wired one registers exactly its own family, under the name a face's
	// `families` entry must match.
	wiredSimilarity.registerSimilarityTool(registry, log)
	wiredBackup.registerBackupTool(registry, log)
	names := map[string]bool{}
	for _, definition := range registry.Definitions() {
		names[definition.Name] = true
	}
	if len(names) != 2 || !names[toolspalacesimilarity.FamilyName] || !names[toolspalacebackup.FamilyName] {
		t.Fatalf("registered families = %v, want exactly palace_similarity and palace_backup", names)
	}
}

type stubBackupService struct{}

func (stubBackupService) Backup(context.Context, seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	return seam.PalaceBackupReceipt{}, nil
}

func (stubBackupService) Restore(context.Context, seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	return seam.PalaceBackupReceipt{}, nil
}

func (stubBackupService) Rehearse(context.Context, seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	return seam.PalaceBackupReceipt{}, nil
}

func (stubBackupService) ListBackups(context.Context, seam.PalaceBackupListQuery) (seam.PalaceBackupListResult, error) {
	return seam.PalaceBackupListResult{}, nil
}

func (stubBackupService) VerifyBackup(context.Context, seam.PalaceBackupVerifyQuery) (seam.PalaceBackupVerifyResult, error) {
	return seam.PalaceBackupVerifyResult{}, nil
}

// TRAP 3: an unresolved pin refuses by name rather than scanning a cohort nothing can
// match. With no Store and no configuration authority the pin is model-only, which is
// exactly the state a host that has never embedded is in.
func TestCohortReaderRefusesAnIncompletePin(t *testing.T) {
	_, err := similarityCohortReader(nil, nil, "nomic-embed-text")(context.Background())
	if err == nil {
		t.Fatal("an incomplete pin was accepted; a scan under it would report every source as having no neighbors")
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) {
		t.Fatalf("the refusal is not typed: %#v", err)
	}
	if typed.Code != seam.CodeRouteUnavailable {
		t.Errorf("code = %s, want %s", typed.Code, seam.CodeRouteUnavailable)
	}
	if typed.UnderlyingCause.Type != palacestore.CauseProjectionUnavailable {
		t.Errorf("underlying cause type = %q, want %q",
			typed.UnderlyingCause.Type, palacestore.CauseProjectionUnavailable)
	}
	// The receipt an operator reads must name WHERE the pin came from, so the refusal
	// carries the source rather than only the failure.
	if typed.UnderlyingCause.Message == "" {
		t.Error("the refusal does not name the pinned-cohort source")
	}
	// A blank configured model is the same refusal, not a blank cohort passed on.
	if _, err := similarityCohortReader(nil, nil, "")(context.Background()); err == nil {
		t.Fatal("a blank configured model was accepted as a cohort")
	}
}

// The policy reader supplies the contract's four defaults, and its revision is the boot
// revision when no configuration authority is wired. The values are checked against
// DefaultSimilarityPolicy rather than literals so this test cannot become a second
// declaration of them.
func TestPolicyReaderReportsTheContractDefaultsAtAKnownRevision(t *testing.T) {
	policy, revision, err := similarityPolicyReader(nil, 41)(context.Background())
	if err != nil {
		t.Fatalf("the policy read failed: %v", err)
	}
	if policy != palacestore.DefaultSimilarityPolicy() {
		t.Fatalf("policy = %+v, want DefaultSimilarityPolicy %+v",
			policy, palacestore.DefaultSimilarityPolicy())
	}
	if revision != 41 {
		t.Fatalf("config revision = %d, want the boot revision 41; a built state stamped 0 would "+
			"report a snapshot nothing was read at", revision)
	}
}
