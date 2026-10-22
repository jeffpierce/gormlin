package palacebackup

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"reflect"
	"testing"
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

type accNoService struct{ seam.PalaceBackupService }

// accWithSets can also answer the read-only set lookup.
type accWithSets struct{ accNoService }

func (accWithSets) BackupSetDatabases(_ context.Context, setID string) ([]string, error) {
	return []string{"jeff", "prime"}, nil
}
func (accWithSets) BackupListDatabases(_ context.Context, database string) ([]string, error) {
	if database == "" {
		return []string{"codex", "jeff", "prime"}, nil
	}
	return []string{"jeff", "prime"}, nil
}

func TestEveryActionAsksTheGateBeforeTheServiceRuns(t *testing.T) {
	read, write := seam.PalaceAccessClassRead, seam.PalaceAccessClassWrite
	req := func(action string, class seam.PalaceAccessClass, dbs ...string) seam.PalaceAccessRequest {
		return seam.PalaceAccessRequest{Family: FamilyName, Action: action, Class: class, Databases: dbs}
	}
	cases := []struct {
		name, args string
		want       seam.PalaceAccessRequest
	}{
		{"backup, case-variant key", `{"action":"backup","command_id":"c","DATABASES":["prime","codex"]}`, req("backup", write, "prime", "codex")},
		{"rehearse", `{"action":"rehearse","command_id":"c","databases":["prime"],"target_dir":"x"}`, req("rehearse", write, "prime")},
		{"restore writes the set's databases", `{"action":"restore","command_id":"c","set_id":"s1","target_dir":"x"}`, req("restore", write, "jeff", "prime")},
		{"verify reads the set's databases", `{"action":"verify","set_id":"s1"}`, req("verify", read, "jeff", "prime")},
		{"list reads every disclosed database", `{"action":"list"}`, req("list", read, "codex", "jeff", "prime")},
		{"list filtered reads the co-members too", `{"action":"list","database":"prime"}`, req("list", read, "jeff", "prime")},
	}
	for _, c := range cases {
		gate := &accGate{err: errors.New("ERR-PALACE-ACCESS: refused")}
		ctx := seam.WithPalaceGate(context.Background(), gate)
		_, err := Handler(accWithSets{})(ctx, tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(c.args)})
		if err != gate.err {
			t.Fatalf("%s: refusal was not returned unchanged: %v", c.name, err)
		}
		if len(gate.got) != 1 || !reflect.DeepEqual(gate.got[0], c.want) {
			t.Fatalf("%s: gate saw %#v, want %#v", c.name, gate.got, c.want)
		}
	}
}

// A gated call whose service cannot resolve a set must fail closed: the gate
// is never asked about databases nobody could name, and the service never runs.
func TestSetActionsFailClosedWhenTheServiceCannotResolveSets(t *testing.T) {
	for _, args := range []string{`{"action":"restore","command_id":"c","set_id":"s1","target_dir":"x"}`, `{"action":"verify","set_id":"s1"}`, `{"action":"list"}`} {
		gate := &accGate{}
		ctx := seam.WithPalaceGate(context.Background(), gate)
		_, err := Handler(accNoService{})(ctx, tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(args)})
		if err == nil || len(gate.got) != 0 {
			t.Fatalf("%s: err=%v gate=%#v; want a refusal without asking the gate", args, err, gate.got)
		}
	}
}
