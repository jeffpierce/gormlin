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

// failingAgents is a Palace agents reader whose read fails with a typed cause.
type failingAgents struct{}

func (failingAgents) ReadStandingAgent(context.Context, seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	return nil, seam.TypedError{Code: seam.CodeAgentUnavailable, Message: "The standing-agent definition is unavailable.",
		UnderlyingCause: seam.UnderlyingCause{Source: "config", Type: "palace_agents_unavailable"}}
}

func (failingAgents) ListStandingAgents(context.Context) ([]seam.StandingAgentDefinition, []seam.StandingAgentRefusal, error) {
	return nil, nil, nil
}

// Boot reads the DAG before the Palace is open (2026-11-29 15:08:40.10, 408 ms
// ahead of "palace agents database ready"). That read must leave the agent
// unresolved instead of warning that it is missing, and a read that really
// fails afterwards must name its typed cause.
func TestDAGAgentSummaryWaitsForThePalaceAgentsReader(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	seed := config.Defaults().WithDataRoot(root)
	seed.BootstrapConfigPath = filepath.Join(root, "gormlin.json")
	a := open(t, ctx, root, seed, log)
	defer a.Close()

	id := seam.OpaqueID("agent:test:main")
	rows, err := a.HydrateDAGAgents(ctx, 1, []seam.DAGAgentSummary{{StandingAgentID: id}})
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].DefinitionRefusal != nil || rows[0].Enabled != nil {
		t.Fatalf("before the reader is installed the row must stay unresolved, got %+v", rows[0])
	}
	if strings.Contains(logs.String(), "standing agent summary unavailable") {
		t.Fatalf("a read before the reader is installed warned about a failure that has not happened:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "palace_agents_reader_not_installed") {
		t.Fatalf("no receipt says why the summary was deferred:\n%s", logs.String())
	}

	logs.Reset()
	a.SetStandingAgentEntries(failingAgents{})
	rows, err = a.HydrateDAGAgents(ctx, 1, []seam.DAGAgentSummary{{StandingAgentID: id}})
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].DefinitionRefusal == nil {
		t.Fatalf("a read that failed after the install must still refuse, got %+v", rows[0])
	}
	if !strings.Contains(logs.String(), `"cause_type":"palace_agents_unavailable"`) {
		t.Fatalf("the warn line drops the typed cause:\n%s", logs.String())
	}
}
