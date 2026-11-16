package config_test

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type personTurnAgents struct{ instructions string }

func (a personTurnAgents) ReadStandingAgent(_ context.Context, id seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	return &seam.StandingAgentDefinition{StandingAgentID: id, Revision: 7, AgentDefEntry: 7, DisplayName: "Prime", Enabled: true,
		Standing: true, Instructions: a.instructions}, nil
}

func (a personTurnAgents) ListStandingAgents(context.Context) ([]seam.StandingAgentDefinition, []seam.StandingAgentRefusal, error) {
	return nil, nil, nil
}

// The name saved in Admin reaches the identity text of the very next turn, a
// later edit replaces it without a restart, clearing it restores the entries'
// own text, and no log line carries the name at any point.
func TestPersonNameReachesTheNextTurnAndNeverTheLog(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	seed := config.Defaults().WithDataRoot(root)
	seed.BootstrapConfigPath = filepath.Join(root, "gormlin.json")
	a := open(t, ctx, root, seed, log)
	defer a.Close()
	const entries = "Soul:\nSOUL\n\nRole:\nROLE"
	a.SetStandingAgentEntries(personTurnAgents{instructions: entries})

	apply := func(name string) seam.ConfigApplyReceipt {
		t.Helper()
		view, err := a.ReadConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		receipt, err := a.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), Source: "admin",
			ExpectedRevision: view.Revision, Patch: seam.ConfigPatch{General: &seam.GeneralPatch{PersonName: &name}}})
		if err != nil {
			t.Fatal(err)
		}
		return receipt
	}
	turn := func() *seam.StandingAgentDefinition {
		t.Helper()
		definition, err := a.ResolveStandingAgent(ctx, seam.ConfigRevision{}, seam.StandingAgentID)
		if err != nil || definition == nil {
			t.Fatalf("resolve: %v, %v", definition, err)
		}
		return definition
	}

	if got := turn().EffectiveInstructions(); got != entries {
		t.Fatalf("with no name the identity text changed: %q", got)
	}
	if r := apply("Zoë"); r.Outcome != "applied" {
		t.Fatalf("set name: %+v", r)
	}
	if view, _ := a.ReadConfig(ctx); view.General.PersonName != "Zoë" {
		t.Fatalf("read back %q, want Zoë", view.General.PersonName)
	}
	if got := turn().EffectiveInstructions(); got != entries+"\n\nPerson:\nThe person you work with asks to be called Zoë." {
		t.Fatalf("identity text = %q", got)
	}
	if r := apply("李雷"); r.Outcome != "applied" {
		t.Fatalf("rename: %+v", r)
	}
	if got := turn().PersonName; got != "李雷" {
		t.Fatalf("next turn after an edit has %q, want 李雷 without a restart", got)
	}
	if r := apply("Zoë <script>"); r.Outcome != "rejected" || strings.Contains(r.Message, "Zoë") {
		t.Fatalf("invalid name receipt = %+v, want rejected without the value", r)
	}
	if r := apply(""); r.Outcome != "applied" {
		t.Fatalf("clear name: %+v", r)
	}
	if got := turn().EffectiveInstructions(); got != entries {
		t.Fatalf("cleared name left identity text %q", got)
	}
	out := logs.String()
	for _, leaked := range []string{"Zoë", `Zoë`, "李雷", `李`} {
		if strings.Contains(out, leaked) {
			t.Fatalf("the name reached the log (%q):\n%s", leaked, out)
		}
	}
	if !strings.Contains(out, "configuration action committed") {
		t.Fatalf("no apply receipts were captured, so the log check proved nothing:\n%s", out)
	}
}
