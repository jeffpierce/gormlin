package palacecrosslink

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
	accReader struct {
		seam.PalaceCrosslinkQueryService
	}
	accWriter struct {
		seam.PalaceCrosslinkMutationService
	}
)

func TestEveryActionAsksTheGateBeforeTheServiceRuns(t *testing.T) {
	read, write := seam.PalaceAccessClassRead, seam.PalaceAccessClassWrite
	req := func(action string, class seam.PalaceAccessClass, dbs ...string) seam.PalaceAccessRequest {
		return seam.PalaceAccessRequest{Family: FamilyName, Action: action, Class: class, Databases: dbs}
	}
	cases := []struct {
		name, args string
		want       seam.PalaceAccessRequest
	}{
		{"query", `{"action":"query","database":"prime","memory_id":1}`, req("query", read, "prime")},
		{"follow names database plus every scope entry", `{"action":"follow","DATABASE":"prime","memory_id":1,"databases":["jeff","prime"]}`, req("follow", read, "prime", "jeff")},
		{"link writes both ends", `{"action":"link","command_id":"c","source_db":"gormlin","source_id":1,"target_db":"prime","target_id":2,"relation_type":"r","class":1,"strength":1,"expected_revision":0}`, req("link", write, "gormlin", "prime")},
		{"unlink writes both ends", `{"action":"unlink","command_id":"c","SOURCE_DB":"gormlin","source_id":1,"target_db":"prime","target_id":2,"relation_type":"r","class":1,"expected_revision":0}`, req("unlink", write, "gormlin", "prime")},
	}
	for _, c := range cases {
		gate := &accGate{err: errors.New("ERR-PALACE-ACCESS: refused")}
		ctx := seam.WithPalaceGate(context.Background(), gate)
		_, err := Handler(accReader{}, accWriter{})(ctx, tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(c.args)})
		if err != gate.err {
			t.Fatalf("%s: refusal was not returned unchanged: %v", c.name, err)
		}
		if len(gate.got) != 1 || !reflect.DeepEqual(gate.got[0], c.want) {
			t.Fatalf("%s: gate saw %#v, want %#v", c.name, gate.got, c.want)
		}
	}
}
