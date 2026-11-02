package palacemaintenance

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

type accNoService struct{ seam.PalaceMaintenanceService }

func TestEveryActionAsksTheGateBeforeTheServiceRuns(t *testing.T) {
	read, write := seam.PalaceAccessClassRead, seam.PalaceAccessClassWrite
	repair := func(action string) string {
		return `{"action":"repair","DATABASE":"prime","repair_action":"` + action + `"}`
	}
	req := func(action string, class seam.PalaceAccessClass) seam.PalaceAccessRequest {
		return seam.PalaceAccessRequest{Family: FamilyName, Action: action, Class: class, Databases: []string{"prime"}}
	}
	cases := []struct {
		name, args string
		want       seam.PalaceAccessRequest
	}{
		{"audit", `{"action":"audit","database":"prime"}`, req("audit", read)},
		{"repair_subjects writes", repair("repair_subjects"), req("repair", write)},
		{"prune_edges only reports", repair("prune_edges"), req("repair", read)},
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
