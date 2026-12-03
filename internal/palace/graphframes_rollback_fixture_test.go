//go:build !palacescale

package palace

// graphframes_rollback_fixture_test.go — the Palace directories the graph
// frame rollback witness (testdata/graphframes_rollback_witness.go.txt) opens
// with the wave 2 build (61309bc1d), gormlin_bugs:582. <dir>/crash holds the
// files a kill leaves with graph frames (and save and embed frames) in the
// journal; <dir>/clean is the same Palace after this build's Close.
// manifest.txt lists every memory and every stored graph row in the format
// the witness prints. Run only with GORMLIN_GRAPHFRAMES_FIXTURE=<empty dir>.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGraphframesRollbackFixture(t *testing.T) {
	root := os.Getenv("GORMLIN_GRAPHFRAMES_FIXTURE")
	if root == "" {
		t.Skip("set GORMLIN_GRAPHFRAMES_FIXTURE to an empty directory to write the graph frame rollback fixture")
	}
	ctx := context.Background()
	store, dir, logs := stateTestStore(t)
	ids := []int64{}
	for i := 0; i < 5; i++ {
		ids = append(ids, engineTestSave(t, store, fmt.Sprintf("fixture-%d", i), fmt.Sprintf("pokemon %d", i), fmt.Sprintf("entry %d of the fixture", i)))
	}
	stateTestEmbed(t, store, "operator-embed", ids[0])
	strength := 0.8
	for _, m := range []seam.PalaceGraphMutation{
		{CommandID: "link-0-1", Action: "link", SourceID: ids[0], TargetID: ids[1], RelationType: "evolves_to", Strength: &strength},
		{CommandID: "link-1-2-both", Action: "link", SourceID: ids[1], TargetID: ids[2], RelationType: "relates_to", Strength: &strength, Bidirectional: true},
		{CommandID: "link-3-4", Action: "link", SourceID: ids[3], TargetID: ids[4], RelationType: "depends_on", Strength: &strength},
		{CommandID: "unlink-3-4", Action: "unlink", SourceID: ids[3], TargetID: ids[4], RelationType: "depends_on"},
		{CommandID: "link-4-0", Action: "link", SourceID: ids[4], TargetID: ids[0], RelationType: "relates_to", Strength: &strength},
	} {
		m.Database = "main"
		if _, err := store.MutateGraph(ctx, m); err != nil {
			t.Fatalf("%s: %v", m.CommandID, err)
		}
	}
	engineTestSave(t, store, "late", "late", "saved after the graph frames")
	published, _ := publishedNow(store, "main")
	manifest := fixtureManifest(published) + graphManifest(published)
	crash := filepath.Join(root, "crash")
	copyDirFiles(t, dir, crash)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	copyDirFiles(t, dir, filepath.Join(root, "clean"))
	if err := os.WriteFile(filepath.Join(root, "manifest.txt"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("crash journal frames by action: %v", walActions(t, journalPath(crash, "main")))
	t.Logf("clean journal frames by action: %v", walActions(t, journalPath(filepath.Join(root, "clean"), "main")))
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, `msg="palace graph mutation"`) || strings.Contains(line, "trigger=close") {
			t.Logf("log: %s", line)
		}
	}
	t.Logf("manifest:\n%s", manifest)
}

// graphManifest is the graph revision and every stored row, out-edges and
// in-edges by bucket, sorted; the wave 2 witness prints the same lines.
func graphManifest(engine *snapshotData) string {
	var rows []string
	for _, index := range []struct {
		name  string
		edges map[int64][]*Edge
	}{{"out", engine.OutEdges}, {"in", engine.InEdges}} {
		for bucket, edges := range index.edges {
			for _, e := range edges {
				if e != nil {
					rows = append(rows, fmt.Sprintf("%s bucket=%d source=%d target=%d relation=%q class=%d strength=%.3f bidirectional=%v created_by=%q",
						index.name, bucket, e.SourceID, e.TargetID, e.RelationType, int(e.Class), e.Strength, e.Bidirectional, e.CreatedBy))
				}
			}
		}
	}
	sort.Strings(rows)
	return fmt.Sprintf("graph_revision=%d rows=%d\n%s\n", engine.GraphRevision, len(rows), strings.Join(rows, "\n"))
}
