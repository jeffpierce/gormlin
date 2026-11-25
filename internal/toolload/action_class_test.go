package toolload_test

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palacebackup"
	"github.com/jeffpierce/gormlin/internal/tools/palacebootstrap"
	"github.com/jeffpierce/gormlin/internal/tools/palacecitations"
	"github.com/jeffpierce/gormlin/internal/tools/palacecrosslink"
	"github.com/jeffpierce/gormlin/internal/tools/palacegraph"
	"github.com/jeffpierce/gormlin/internal/tools/palaceindex"
	"github.com/jeffpierce/gormlin/internal/tools/palacemaintenance"
	"github.com/jeffpierce/gormlin/internal/tools/palacesemantic"
	"github.com/jeffpierce/gormlin/internal/tools/palacesimilarity"
	"github.com/jeffpierce/gormlin/internal/tools/permissionask"
	"github.com/jeffpierce/gormlin/internal/tools/teams"
)

// Every family/action pair the real tool packages register has a declared
// action class; an unnamed pair would run as external and log
// "tool action class unclassified" at boot (as jobs/goal_move and
// dag/rule_hold did). The catalog is the deferred-loading one plus the
// definitions it leaves out (the other Palace families, teams, permission).
// harness_screenshot is defined inline in cmd/gormlin and is not walked here.
func TestEveryRegisteredToolActionIsClassified(t *testing.T) {
	registry := catalogRegistry(t)
	noop := func(_ context.Context, _ tools.ToolCall) (string, error) { return "", nil }
	for _, d := range []tools.ToolDefinition{
		palacegraph.Definition(), palacesemantic.Definition(), palaceindex.Definition(), palacecrosslink.Definition(),
		palacemaintenance.Definition(), palacesimilarity.Definition(), palacebackup.Definition(), palacecitations.Definition(),
		palacebootstrap.Definition(), teams.Definition(), permissionask.Definition(),
	} {
		registry.Register(d, noop)
	}
	walked := 0
	for _, def := range registry.Definitions() {
		walked++
		for _, pair := range tools.UnclassifiedActions(def) {
			t.Errorf("%s/%s has no entry in actionClassTable (internal/tools/action_class.go)", pair.Family, pair.Action)
		}
	}
	if walked < 20 {
		t.Fatalf("walked only %d tool definitions; the catalog did not assemble", walked)
	}
}
