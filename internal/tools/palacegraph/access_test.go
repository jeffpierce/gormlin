package palacegraph

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// accGate records every request and refuses it. A service call after a refusal
// would hit a nil embedded interface below and panic.
type accGate struct {
	got []seam.PalaceAccessRequest
	err error
}

func (g *accGate) Authorize(_ context.Context, r seam.PalaceAccessRequest) error {
	g.got = append(g.got, r)
	return g.err
}
func (g *accGate) Visible(string) bool { return true }

type (
	accQuery    struct{ seam.PalaceGraphService }
	accMutation struct {
		seam.PalaceGraphMutationService
	}
	accContext struct{ seam.PalaceGraphContextService }
)

func TestEveryActionAsksTheGateBeforeTheServiceRuns(t *testing.T) {
	read, write := seam.PalaceAccessClassRead, seam.PalaceAccessClassWrite
	req := func(action string, class seam.PalaceAccessClass, db string) seam.PalaceAccessRequest {
		return seam.PalaceAccessRequest{Family: FamilyName, Action: action, Class: class, Databases: []string{db}}
	}
	cases := []struct {
		name, args string
		want       seam.PalaceAccessRequest
	}{
		{"query", `{"action":"query","database":"prime","memory_id":1}`, req("query", read, "prime")},
		{"context", `{"action":"context","database":"prime","seed_ids":[1]}`, req("context", read, "prime")},
		{"expand", `{"action":"expand","database":"prime","seed_ids":[1],"fanout_cap":1,"visited_node_cap":1}`, req("expand", read, "prime")},
		{"link with case-variant key", `{"action":"link","command_id":"c","DATABASE":"gormlin","source_id":1,"target_id":2,"relation_type":"r","expected_revision":0,"strength":1}`, req("link", write, "gormlin")},
		{"unlink", `{"action":"unlink","command_id":"c","database":"gormlin","source_id":1,"target_id":2,"relation_type":"r","expected_revision":0}`, req("unlink", write, "gormlin")},
	}
	for _, c := range cases {
		gate := &accGate{err: errors.New("ERR-PALACE-ACCESS: refused")}
		ctx := seam.WithPalaceGate(context.Background(), gate)
		_, err := Handler(accQuery{}, accMutation{}, accContext{})(ctx, tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(c.args)})
		if err != gate.err {
			t.Fatalf("%s: refusal was not returned unchanged: %v", c.name, err)
		}
		if len(gate.got) != 1 || !reflect.DeepEqual(gate.got[0], c.want) {
			t.Fatalf("%s: gate saw %#v, want %#v", c.name, gate.got, c.want)
		}
	}
}
