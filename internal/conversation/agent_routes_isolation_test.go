package conversation

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

// Boot scans every elected identity. A corrupt first definition gets its own
// refusal while the later healthy agent still gains a canonical route.
func TestEnsureConfiguredAgentRoutesContinuesAfterCorruptDefinition(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "boot.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err := l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	seed, _, err := config.Seed(config.Flags{DataRoot: t.TempDir()}, log)
	if err != nil {
		t.Fatal(err)
	}
	const bad, good, missing, nonstanding = "agent:bad:main", "agent:good:main", "agent:missing:main", "agent:manual:main"
	seed.StandingAgentRevisions = map[string]uint64{bad: 1, good: 1, missing: 1, nonstanding: 1}
	raw, err := json.Marshal(seed)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.Exec(ctx, `INSERT INTO configuration_revisions(revision,snapshot_json,created_at) VALUES(1,?,?)`, string(raw), now); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO configuration_active(singleton,revision,bootstrap_file_digest) VALUES(1,1,'absent')`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{bad, good, missing, nonstanding} {
		if _, err := tx.Exec(ctx, `INSERT INTO standing_agents(standing_agent_id,created_at) VALUES(?,?)`, id, now); err != nil {
			t.Fatal(err)
		}
		if _, err := createRootTx(ctx, tx, seam.OpaqueID(id), "Root"); err != nil {
			t.Fatal(err)
		}
	}
	name, enabled, standing := "Good", true, true
	goodBody := seam.StandingAgentBody{Name: &name, Enabled: &enabled, Standing: &standing}
	digest, err := standingagent.PalaceDefinitionDigest(good, 1, goodBody)
	if err != nil {
		t.Fatal(err)
	}
	if err := standingagent.WriteSourceTx(ctx, tx, seam.StandingAgentElectedSource{StandingAgentID: good, Revision: 1, ConfigRevision: 1,
		Reference:  seam.PalaceInstructionRef{Database: "agents", MemoryID: 7, Digest: strings.Repeat("a", 64)},
		BodyDigest: strings.Repeat("b", 64), DefinitionDigest: digest}); err != nil {
		t.Fatal(err)
	}
	missingDigest, err := standingagent.PalaceDefinitionDigest(missing, 1, goodBody)
	if err != nil {
		t.Fatal(err)
	}
	if err := standingagent.WriteSourceTx(ctx, tx, seam.StandingAgentElectedSource{StandingAgentID: missing, Revision: 1, ConfigRevision: 1,
		Reference:  seam.PalaceInstructionRef{Database: "agents", MemoryID: 8, Digest: strings.Repeat("c", 64)},
		BodyDigest: strings.Repeat("d", 64), DefinitionDigest: missingDigest}); err != nil {
		t.Fatal(err)
	}
	manualName, notStanding := "Manual", false
	manualBody := seam.StandingAgentBody{Name: &manualName, Enabled: &enabled, Standing: &notStanding}
	manualDigest, err := standingagent.PalaceDefinitionDigest(nonstanding, 1, manualBody)
	if err != nil {
		t.Fatal(err)
	}
	if err := standingagent.WriteSourceTx(ctx, tx, seam.StandingAgentElectedSource{StandingAgentID: nonstanding, Revision: 1, ConfigRevision: 1,
		Reference:  seam.PalaceInstructionRef{Database: "agents", MemoryID: 9, Digest: strings.Repeat("e", 64)},
		BodyDigest: strings.Repeat("f", 64), DefinitionDigest: manualDigest}); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO standing_agent_definitions(standing_agent_id,definition_revision,display_name,enabled,instructions,default_model_binding_id,digest,config_revision,created_at,persona_ref_json,role_ref_json) VALUES(?,1,'Bad',1,'','','corrupt',1,?,'','')`, bad, now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	authority, err := config.OpenAuthority(ctx, l, seed, log)
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close()
	authority.ConfigureStandingAgentPalace(nil, bootDefinitionResolver{ledger: l, body: goodBody, nonstanding: manualBody})
	view, err := authority.ReadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.StandingAgents) != 2 || view.StandingAgents[0].StandingAgentID != good ||
		view.StandingAgents[1].StandingAgentID != nonstanding || view.StandingAgents[1].Standing ||
		len(view.StandingAgentRefusals) != 2 || view.StandingAgentRefusals[0].StandingAgentID != bad ||
		view.StandingAgentRefusals[0].Code != seam.CodeAgentUnavailable || view.StandingAgentRefusals[0].Cause != "definition_corrupt" ||
		view.StandingAgentRefusals[1].StandingAgentID != missing || view.StandingAgentRefusals[1].Code != seam.CodeAgentUnavailable ||
		view.StandingAgentRefusals[1].Cause != "agent_snapshot_missing" {
		t.Fatalf("config readback lost healthy agent or corrupt-agent refusal: %+v", view)
	}
	store := NewStore(l, log)
	store.SetStandingAgentAuthority(authority)
	report, err := store.EnsureConfiguredAgentRoutes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Initialized) != 1 || report.Initialized[0].Target.StandingAgentID != good {
		t.Fatalf("healthy agent route did not initialize: %+v", report)
	}
	if len(report.Unaddressable) != 2 || report.Unaddressable[0].StandingAgentID != bad ||
		report.Unaddressable[0].Reason != "ERR-AGENT-UNAVAILABLE:definition_corrupt" ||
		report.Unaddressable[1].StandingAgentID != missing || report.Unaddressable[1].Reason != "ERR-AGENT-UNAVAILABLE:agent_snapshot_missing" {
		t.Fatalf("corrupt agent refusal missing: %+v", report.Unaddressable)
	}
	if _, err := store.ReadAgentRoute(ctx, good); err != nil {
		t.Fatalf("healthy route was not committed: %v", err)
	}
	if _, err := store.ReadAgentRoute(ctx, nonstanding); err == nil {
		t.Fatal("nonstanding agent gained a boot route")
	}
}

type bootDefinitionResolver struct {
	ledger      *ledger.Ledger
	body        seam.StandingAgentBody
	nonstanding seam.StandingAgentBody
}

func (r bootDefinitionResolver) ResolveStandingAgentCapture(ctx context.Context, source seam.StandingAgentElectedSource) (seam.StandingAgentBody, error) {
	// This succeeds only if boot released every ledger writer before asking
	// Palace for its captured body.
	probeCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	tx, err := r.ledger.BeginWrite(probeCtx)
	if err != nil {
		return seam.StandingAgentBody{}, err
	}
	_ = tx.Rollback()
	if source.StandingAgentID == "agent:missing:main" {
		return seam.StandingAgentBody{}, seam.TypedError{Code: seam.CodeAgentUnavailable,
			UnderlyingCause: seam.UnderlyingCause{Source: "palace", Type: "agent_snapshot_missing"}}
	}
	if source.StandingAgentID == "agent:manual:main" {
		return r.nonstanding, nil
	}
	return r.body, nil
}

// A malformed route for one agent must not hide the healthy agent's route
// from Teams or presence in the same catalog snapshot.
func TestReadAgentRoutesKeepsHealthyAgentAfterInvalidRoute(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "routes.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err := l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	const bad, good = "agent:bad:main", "agent:good:main"
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, id := range []string{bad, good} {
		if _, err := tx.Exec(ctx, `INSERT INTO standing_agents(standing_agent_id,created_at) VALUES(?,?)`, id, now); err != nil {
			t.Fatal(err)
		}
	}
	goodRoot, err := createRootTx(ctx, tx, seam.OpaqueID(good), "Good")
	if err != nil {
		t.Fatal(err)
	}
	// The bad route's owner disagrees with its conversation target. It is a
	// per-agent refusal; the independent good route remains readable.
	for _, id := range []string{bad, good} {
		if _, err := tx.Exec(ctx, `INSERT INTO standing_routes(standing_route_id,route_key,standing_agent_id,conversation_id,route_revision,created_at) VALUES(?,?,?,?,1,?)`,
			string(seam.NewOpaqueID()), id, id, string(goodRoot.ConversationID), now); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	_, routes, unavailable, err := NewStore(l, log).ReadAgentRoutes(ctx, []seam.OpaqueID{bad, good})
	if err != nil {
		t.Fatal(err)
	}
	if routes[good].Target.ConversationID != goodRoot.ConversationID {
		t.Fatalf("healthy route lost: %+v", routes[good])
	}
	if _, found := routes[bad]; found {
		t.Fatal("invalid route was published")
	}
	if unavailable[bad] != "ERR-AGENT-UNAVAILABLE:agent_route_owner_mismatch" {
		t.Fatalf("bad route lost its exact refusal: %q", unavailable[bad])
	}
}
