package palaceindex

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
	accRuns     struct{ seam.PalaceIndexService }
	accCoverage struct {
		seam.PalaceIndexCoverageService
	}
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
		{"status", `{"action":"status","database":"prime"}`, req("status", read, "prime")},
		// The reader trims its name, so the request reports the trimmed one.
		{"coverage reports the trimmed name", `{"action":"coverage","database":"  prime "}`, req("coverage", read, "prime")},
		{"start with case-variant key", `{"action":"start","DATABASE":"codex","command_id":"c"}`, req("start", write, "codex")},
		{"stop", `{"action":"stop","database":"codex","command_id":"c","run_id":"r","expected_attempt":1}`, req("stop", write, "codex")},
		{"resume", `{"action":"resume","database":"codex","command_id":"c","run_id":"r","expected_attempt":1}`, req("resume", write, "codex")},
	}
	for _, c := range cases {
		gate := &accGate{err: errors.New("ERR-PALACE-ACCESS: refused")}
		ctx := seam.WithPalaceGate(context.Background(), gate)
		_, err := Handler(accRuns{}, accCoverage{})(ctx, tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(c.args)})
		if err != gate.err {
			t.Fatalf("%s: refusal was not returned unchanged: %v", c.name, err)
		}
		if len(gate.got) != 1 || !reflect.DeepEqual(gate.got[0], c.want) {
			t.Fatalf("%s: gate saw %#v, want %#v", c.name, gate.got, c.want)
		}
	}
}
