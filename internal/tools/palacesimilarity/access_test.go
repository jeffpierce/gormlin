package palacesimilarity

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
// would hit the nil embedded interface below and panic.
type accGate struct {
	got []seam.PalaceAccessRequest
	err error
}

func (g *accGate) Authorize(_ context.Context, r seam.PalaceAccessRequest) error {
	g.got = append(g.got, r)
	return g.err
}
func (g *accGate) Visible(string) bool { return true }

type accNoService struct{ seam.PalaceSimilarityService }

func TestEveryActionAsksTheGateBeforeTheServiceRuns(t *testing.T) {
	cases := []struct {
		name, args string
		want       seam.PalaceAccessRequest
	}{
		{"neighbors", `{"action":"neighbors","database":"prime","memory_id":1}`,
			seam.PalaceAccessRequest{Family: FamilyName, Action: "neighbors", Class: seam.PalaceAccessClassRead, Databases: []string{"prime"}}},
		{"stats with case-variant key", `{"action":"stats","DATABASE":"user"}`,
			seam.PalaceAccessRequest{Family: FamilyName, Action: "stats", Class: seam.PalaceAccessClassRead, Databases: []string{"user"}}},
	}
	for _, c := range cases {
		gate := &accGate{err: errors.New("ERR-PALACE-ACCESS: refused")}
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
