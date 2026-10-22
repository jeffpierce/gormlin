package palacememory

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// catalogServiceStub is a memory service that CAN enumerate; memoryServiceStub
// (wire_test.go) is one that cannot, which is the second row below.
type catalogServiceStub struct {
	memoryServiceStub
	entries   []seam.PalaceDatabase
	defaultDB string
	err       error
}

func (s catalogServiceStub) Databases(context.Context) ([]seam.PalaceDatabase, string, error) {
	return s.entries, s.defaultDB, s.err
}

// The witness's enumeration leg: a caller that has reached the face learns the
// catalogued names, their descriptions and the configured default without being
// told them out of band (palace-tool-face.v1.md witness plan;
// docs/claude-code-palace-witness-r77-2026-09-21.md leg 1).
func TestPalaceMemoryDatabasesServesTheCatalogAndItsDefault(t *testing.T) {
	service := catalogServiceStub{
		entries: []seam.PalaceDatabase{
			{Name: "prime", Description: "standing", CreatedAt: "2026-09-21T00:00:00Z"},
			{Name: "witness", Description: "disposable", CreatedAt: "2026-09-22T00:00:00Z"},
		},
		defaultDB: "prime",
	}
	var wire databasesResult
	decodeJSONBlock(t, callTool(t, Handler(service), `{"action":"databases"}`), &wire)
	if wire.Total != 2 || len(wire.Databases) != 2 {
		t.Fatalf("catalog = %+v", wire)
	}
	if wire.Databases[0].Name != "prime" || wire.Databases[1].Name != "witness" {
		t.Errorf("catalog order/names = %+v", wire.Databases)
	}
	if wire.Databases[1].Description != "disposable" || wire.Databases[1].CreatedAt == "" {
		t.Errorf("catalog entry lost its metadata: %+v", wire.Databases[1])
	}
	if wire.DefaultDatabase != "prime" || !wire.UntrustedData {
		t.Errorf("default/untrusted marking = %+v", wire)
	}
}

func TestCatalogLabelsCapturedPersonalDatabaseAsEffectiveForAgent(t *testing.T) {
	service := catalogServiceStub{entries: []seam.PalaceDatabase{{Name: "global"}, {Name: "personal"}}, defaultDB: "global"}
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{PersonalPalaceDatabase: "personal"})
	result, err := listDatabases(ctx, service)
	if err != nil {
		t.Fatal(err)
	}
	var wire databasesResult
	decodeJSONBlock(t, result, &wire)
	if wire.DefaultDatabase != "global" || wire.EffectiveDatabase != "personal" ||
		wire.EffectiveDatabaseSource != "standing_agent_personal" || !wire.EffectiveDatabaseAvailable {
		t.Fatalf("catalog mislabeled the agent's effective database: %+v", wire)
	}
}

// An empty catalog is a normal, correct answer and serves [] rather than null,
// so a caller decoding the list does not special-case it.
func TestPalaceMemoryDatabasesEmptyCatalogServesAList(t *testing.T) {
	result := callTool(t, Handler(catalogServiceStub{defaultDB: "prime"}), `{"action":"databases"}`)
	if len(result.Blocks) != 1 {
		t.Fatalf("blocks = %#v", result.Blocks)
	}
	if !strings.Contains(string(result.Blocks[0].Data), `"databases":[]`) {
		t.Fatalf("empty catalog wire = %s", result.Blocks[0].Data)
	}
}

// A service that cannot enumerate is reported unavailable, never as an empty
// catalog: "empty success differs from unavailable/corrupt database"
// (palace-memory-operator.v1.md:21).
func TestPalaceMemoryDatabasesWithoutACatalogIsUnavailable(t *testing.T) {
	_, err := Handler(memoryServiceStub{})(context.Background(),
		tools.ToolCall{Arguments: json.RawMessage(`{"action":"databases"}`)})
	if err == nil || !strings.Contains(err.Error(), string(seam.CodeRouteUnavailable)) {
		t.Fatalf("missing catalog error = %v", err)
	}
}

// The one action with no target refuses a database instead of ignoring it, and
// every other action still requires one.
func TestPalaceMemoryDatabasesTakesNoDatabase(t *testing.T) {
	if _, err := decode(json.RawMessage(`{"action":"databases","database":"prime"}`)); err == nil {
		t.Fatal("a database on the catalog read was accepted")
	}
	if p, err := decode(json.RawMessage(`{"action":"query"}`)); err != nil || p.Database != "" {
		t.Fatalf("query missing its optional standing-agent database: request=%+v err=%v", p, err)
	}
	if _, err := decode(json.RawMessage(`{"action":"databases"}`)); err != nil {
		t.Fatalf("plain catalog read rejected: %v", err)
	}
}
