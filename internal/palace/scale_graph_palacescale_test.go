//go:build palacescale

package palace_test

// scale_graph: graph link and unlink through the real Store.MutateGraph
// (gormlin_bugs:582: Holly's links took 1.3 s through the app). Each rep is
// one call; the lock, I/O and allocation figures are that call's.

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// scaleGraphLink links two seeded memories with a relation the seed never
// uses, so every rep adds a row.
func scaleGraphLink(r *scaleRun, rep int) (float64, map[string]float64, error) {
	source, target := scaleTarget(r.n, rep, 4099), scaleTarget(r.n, rep, 6151)
	if source == target {
		target = scaleTarget(r.n, rep+1, 6151)
	}
	op := fmt.Sprintf("scale-link-%d-%d", r.n, rep)
	strength := 0.5
	receipt, err := r.sess.store.MutateGraph(scaleWriter(op), seam.PalaceGraphMutation{CommandID: op, Database: scaleDB,
		Action: "link", SourceID: source, TargetID: target, RelationType: "depends_on", Strength: &strength})
	if err == nil && receipt.Added != 1 {
		err = fmt.Errorf("link %d->%d added %d rows (already present=%v)", source, target, receipt.Added, receipt.AlreadyPresent)
	}
	return 0, map[string]float64{"added": float64(receipt.Added)}, err
}

// scaleGraphUnlink removes one seeded evolution-line edge. The seed links row
// index i-2 to (i*7919)%(i-2) for every i divisible by 3 (scale_seed), and row
// index j is memory id j+3, so edge i is memory i+1 -> (i*7919)%(i-2)+3,
// relation relates_to (the template's). Each rep takes a different i.
func scaleGraphUnlink(r *scaleRun, rep int) (float64, map[string]float64, error) {
	m := (r.n - 1) / 3
	i := 3 * (1 + (rep*7919+11)%(m-1))
	source, target := int64(i+1), int64((i*7919)%(i-2)+3)
	op := fmt.Sprintf("scale-unlink-%d-%d", r.n, rep)
	receipt, err := r.sess.store.MutateGraph(scaleWriter(op), seam.PalaceGraphMutation{CommandID: op, Database: scaleDB,
		Action: "unlink", SourceID: source, TargetID: target, RelationType: "relates_to"})
	if err == nil && receipt.Removed != 1 {
		err = errors.New("unlink of a seeded edge did not remove exactly one row")
	}
	return 0, map[string]float64{"removed": float64(receipt.Removed)}, err
}
