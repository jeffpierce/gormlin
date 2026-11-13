package palacememory

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// accGate records every request and refuses it. A service call after a refusal
// would hit the nil embedded interface below and panic.
type accGate struct {
	got     []seam.PalaceAccessRequest
	err     error
	visible func(string) bool
}

func (g *accGate) Authorize(_ context.Context, r seam.PalaceAccessRequest) error {
	g.got = append(g.got, r)
	return g.err
}
func (g *accGate) Visible(name string) bool { return g.visible == nil || g.visible(name) }

type accNoService struct{ seam.PalaceMemoryService }

func TestEveryActionAsksTheGateBeforeTheServiceRuns(t *testing.T) {
	read, write := seam.PalaceAccessClassRead, seam.PalaceAccessClassWrite
	cases := []struct {
		name, args string
		want       seam.PalaceAccessRequest
	}{
		{"query", `{"action":"query","database":"prime"}`, seam.PalaceAccessRequest{Family: FamilyName, Action: "query", Class: read, Databases: []string{"prime"}}},
		{"get", `{"action":"get","database":"prime","memory_id":1}`, seam.PalaceAccessRequest{Family: FamilyName, Action: "get", Class: read, Databases: []string{"prime"}}},
		{"databases", `{"action":"databases"}`, seam.PalaceAccessRequest{Family: FamilyName, Action: "databases", Class: read}},
		{"save with case-variant key", `{"action":"save","DATABASE":"user","command_id":"c","memory":{"content":"x"}}`, seam.PalaceAccessRequest{Family: FamilyName, Action: "save", Class: write, Databases: []string{"user"}}},
		{"delete", `{"action":"delete","database":"prime","command_id":"c","memory":{"id":3},"expected_updated_at":"t"}`, seam.PalaceAccessRequest{Family: FamilyName, Action: "delete", Class: write, Databases: []string{"prime"}}},
	}
	for _, c := range cases {
		gate := &accGate{err: &Error{Code: seam.Code(seam.CodePalaceAccess), Message: "refused"}}
		ctx := seam.WithPalaceGate(context.Background(), gate)
		_, err := Handler(accNoService{})(ctx, tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(c.args)})
		if err != gate.err {
			t.Fatalf("%s: refusal was not returned unchanged: %v", c.name, err)
		}
		if len(gate.got) != 1 || !reflect.DeepEqual(gate.got[0], c.want) {
			t.Fatalf("%s: gate saw %#v, want %#v", c.name, gate.got, c.want)
		}
	}
}

type accCatalog struct{ accNoService }

func (accCatalog) Databases(context.Context) ([]seam.PalaceDatabase, string, error) {
	return []seam.PalaceDatabase{{Name: "prime"}, {Name: "gormlin"}, {Name: "user"}}, "prime", nil
}

func TestDatabasesActionDropsInvisibleEntriesAndHiddenDefault(t *testing.T) {
	gate := &accGate{visible: func(name string) bool { return name != "prime" && name != "user" }}
	ctx := seam.WithPalaceGate(context.Background(), gate)
	result, err := Handler(accCatalog{})(ctx, tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(`{"action":"databases"}`)})
	if err != nil {
		t.Fatal(err)
	}
	var out databasesResult
	if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
		t.Fatalf("%v in %q", err, result.Content)
	}
	if len(out.Databases) != 1 || out.Databases[0].Name != "gormlin" || out.Total != 1 || out.DefaultDatabase != "" {
		t.Fatalf("hidden databases leaked: %#v", out)
	}
}
