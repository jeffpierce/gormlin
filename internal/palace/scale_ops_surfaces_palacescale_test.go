//go:build palacescale

package palace_test

// scale_ops_surfaces: the routine surfaces past memory/recall/whiff, each on
// its own fresh session with the similarity state not built (nobody read
// similarity or the graph yet this session): graph link and unlink, crosslink
// follow, citation reads, maintenance audit, backup, the browser-answer import
// and the first recall after a save. Setup a measured call needs (a citing
// memory, a crosslink, a save before the recall) runs in the op's prepare
// step, outside the sample.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	scaleSessionOps = append(scaleSessionOps,
		scaleOp{"graph_link", "MutateGraph link of two seeded memories (relates_to), no similarity state built", scaleGraphLink},
		scaleOp{"graph_unlink", "MutateGraph unlink of one seeded edge, no similarity state built", scaleGraphUnlink},
		scaleOp{"crosslink_follow", "CrosslinkService.FollowCrosslinks from a pokedex memory over pokedex+scale_personal", scaleCrosslinkFollow},
		scaleOp{"cite_forward", "CitationsService forward of a memory citing pokedex and scale_personal", scaleCiteForward},
		scaleOp{"cite_backlinks", "CitationsService backlinks of a cited pokedex memory over pokedex+scale_personal", scaleCiteBacklinks},
		scaleOp{"cite_drift", "CitationsService drift over pokedex+scale_personal", scaleCiteDrift},
		scaleOp{"maint_audit", "MaintenanceService.AuditPalace pokedex, page 50, coverage pinned", scaleMaintAudit},
		scaleOp{"backup", "Store.Backup of the whole Palace directory", scaleBackup},
		scaleOp{"answer_import", "Store.ImportAnswer (browser Save answer to Palace): call time; vector in extra", scaleAnswerImport},
		scaleOp{"recall_after_save", "RecallService.RecallSingle right after a save and its vector landed (the per-generation corpus rebuild)", scaleRecallSingle},
	)
	scaleOpPrepare["crosslink_follow"] = scalePrepareCrosslink
	scaleOpPrepare["cite_forward"] = scalePrepareCiting
	scaleOpPrepare["cite_backlinks"] = scalePrepareCiting
	scaleOpPrepare["cite_drift"] = scalePrepareCiting
	scaleOpPrepare["backup"] = scalePrepareBackup
	scaleOpPrepare["recall_after_save"] = scalePrepareSave
	scaleOpPrepare["graph_query_cold"] = func(r *scaleRun, _ int) error { r.sess.surf.similarity.Discard(scaleDB); return nil }
}

// scaleOpPrepare holds per-op setup run before each rep, outside the sample.
var scaleOpPrepare = map[string]func(r *scaleRun, rep int) error{}

// scaleOpMaxReps caps an op's reps below GORMLIN_PALACE_SCALE_REPS.
// The two cold ops are one all-pairs build each (minutes at 30000).
var scaleOpMaxReps = map[string]int{"similarity_cold": 3, "graph_query_cold": 3, "similarity_restart": 3}

const scaleRelation = "relates_to"

func scaleGraphLink(r *scaleRun, rep int) (float64, map[string]float64, error) {
	source, target := scaleTarget(r.n, rep, 7907), scaleTarget(r.n, rep, 6007)
	if source == target {
		target = scaleTarget(r.n, rep+1, 6007)
	}
	return r.link(fmt.Sprintf("scale-link-%d-%d", r.n, rep), source, target)
}

func (r *scaleRun) link(op string, source, target int64) (float64, map[string]float64, error) {
	strength := 0.5
	receipt, err := r.sess.store.MutateGraph(scaleWriter(op), seam.PalaceGraphMutation{CommandID: op, Database: scaleDB, Action: "link",
		SourceID: source, TargetID: target, RelationType: scaleRelation, Strength: &strength})
	return 0, map[string]float64{"added": float64(receipt.Added), "already_present": scaleBool(receipt.AlreadyPresent)}, err
}

// scaleSeededEdge is one edge ScaleReplicate wrote: for row i (i%3 == 0) the
// pair (ids[i-2], ids[(i*7919)%(i-2)]) with ids[k] = k+3.
func scaleSeededEdge(n, rep int) (source, target int64) {
	k := 1 + (rep*7919+11)%((n-1)/3-1)
	i := 3 * k
	return int64(i + 1), int64((i*7919)%(i-2) + 3)
}

func scaleGraphUnlink(r *scaleRun, rep int) (float64, map[string]float64, error) {
	source, target := scaleSeededEdge(r.n, rep)
	op := fmt.Sprintf("scale-unlink-%d-%d", r.n, rep)
	receipt, err := r.sess.store.MutateGraph(scaleWriter(op), seam.PalaceGraphMutation{CommandID: op, Database: scaleDB, Action: "unlink",
		SourceID: source, TargetID: target, RelationType: scaleRelation})
	if err == nil && receipt.Removed == 0 {
		err = fmt.Errorf("seeded edge %d->%d not removed", source, target)
	}
	return 0, map[string]float64{"removed": float64(receipt.Removed)}, err
}

func scalePrepareCrosslink(r *scaleRun, rep int) error {
	strength, id := 0.5, scaleTarget(r.n, rep, 4099)
	op := fmt.Sprintf("scale-xlink-%d-%d", r.n, rep)
	_, err := r.sess.store.MutateCrosslink(scaleWriter(op), seam.PalaceCrosslinkMutation{CommandID: op, Action: "link", SourceDB: scaleDB,
		SourceID: id, TargetDB: scalePersonal, TargetID: int64(1 + rep%12), RelationType: scaleRelation, Strength: &strength})
	return err
}

func scaleCrosslinkFollow(r *scaleRun, rep int) (float64, map[string]float64, error) {
	page, err := r.sess.surf.crosslink.FollowCrosslinks(context.Background(), seam.PalaceCrosslinkFollow{Database: scaleDB,
		MemoryID: scaleTarget(r.n, rep, 4099), Databases: []string{scalePersonal, scaleDB}, Limit: 25})
	if err == nil && len(page.Rows) == 0 {
		err = errors.New("followed no crosslink row")
	}
	return 0, map[string]float64{"rows": float64(len(page.Rows))}, err
}

// scalePrepareCiting saves (and embeds) one memory citing a seeded pokedex
// memory and a personal one; r.ids[rep] is the citing id, r.cited[rep] the
// cited pokedex id.
func scalePrepareCiting(r *scaleRun, rep int) error {
	cited := scaleTarget(r.n, rep, 2903)
	e := scaleRow(r.cfg.seed, r.n+300+rep)
	op := fmt.Sprintf("scale-cite-%d-%d", r.n, rep)
	content := fmt.Sprintf("%s\nCompare with pokedex:%d and the trainer note scale_personal:%d.", e.Row.Content, cited, 1+rep%12)
	mark := r.sess.watch.mark()
	receipt, err := r.sess.store.MutateMemory(scaleWriter(op), seam.PalaceMemoryMutation{CommandID: op, Database: scaleDB, Action: "save",
		Memory: seam.PalaceMemory{MemoryType: e.Row.MemoryType, Subject: e.Row.Subject, Content: content, Keywords: e.Row.Keywords, Tags: e.Row.Tags}})
	if err != nil {
		return err
	}
	r.ids, r.cited = append(r.ids, receipt.Memory.ID), append(r.cited, cited)
	if _, ok := r.sess.watch.waitFor(mark, scaleMsgAuto, receipt.Memory.ID, "indexed", r.cfg.waitTimeout); !ok {
		return errors.New("citing memory's automatic embedding did not settle")
	}
	return nil
}

var scaleCiteScope = []string{scalePersonal, scaleDB}

func (r *scaleRun) cite(q seam.PalaceCitationsQuery) (float64, map[string]float64, error) {
	q.Databases = scaleCiteScope
	reply, err := r.sess.surf.citations.QueryCitations(context.Background(), q)
	return 0, map[string]float64{"forward": float64(len(reply.Forward)), "backlinks": float64(len(reply.Backlinks)),
		"drift": float64(len(reply.Drift)), "visible_total": float64(reply.VisibleTotal)}, err
}

func scaleCiteForward(r *scaleRun, rep int) (float64, map[string]float64, error) {
	return r.cite(seam.PalaceCitationsQuery{Action: "forward", Database: scaleDB, MemoryID: r.ids[len(r.ids)-1]})
}

func scaleCiteBacklinks(r *scaleRun, rep int) (float64, map[string]float64, error) {
	return r.cite(seam.PalaceCitationsQuery{Action: "backlinks", Database: scaleDB, MemoryID: r.cited[len(r.cited)-1]})
}

func scaleCiteDrift(r *scaleRun, rep int) (float64, map[string]float64, error) {
	return r.cite(seam.PalaceCitationsQuery{Action: "drift"})
}

func scaleMaintAudit(r *scaleRun, rep int) (float64, map[string]float64, error) {
	audit, err := r.sess.surf.maintenance.AuditPalace(context.Background(), seam.PalaceMaintenanceAuditQuery{Database: scaleDB, Limit: 50})
	if err == nil && audit.CoverageUnavailable != "" {
		err = fmt.Errorf("audit coverage unavailable: %s", audit.CoverageUnavailable)
	}
	return 0, map[string]float64{"memories": float64(audit.Memories), "embedded": float64(audit.Embedded)}, err
}

// scalePrepareBackup removes the previous rep's backup, so every rep copies
// the same Palace.
func scalePrepareBackup(r *scaleRun, rep int) error {
	return os.RemoveAll(filepath.Join(r.sess.dir, "backups"))
}

func scaleBackup(r *scaleRun, rep int) (float64, map[string]float64, error) {
	result, err := r.sess.store.Backup(scaleWriter(fmt.Sprintf("scale-backup-%d-%d", r.n, rep)))
	return 0, map[string]float64{"files": float64(result.Files), "bytes": float64(result.Bytes)}, err
}

func scaleAnswerImport(r *scaleRun, rep int) (float64, map[string]float64, error) {
	e := scaleRow(r.cfg.seed, r.n+400+rep)
	in := palace.ScaleAnswerImport(scaleAgent, fmt.Sprintf("scale-conv-%d", r.n), fmt.Sprintf("scale-answer-%d-%d", r.n, rep),
		fmt.Sprintf("msg-%d", rep), e.Row.Subject+"\n"+e.Row.Content, "https://bulbapedia.example/wiki/scale")
	ctx := seam.WithWriter(context.Background(), seam.WriterStamp{Kind: seam.WriterKindBrowserImport})
	mark, started := r.sess.watch.mark(), time.Now()
	receipt, err := r.sess.store.ImportAnswer(ctx, scaleDB, in)
	call := msSince(started)
	extra := map[string]float64{"call_ms": call}
	if err != nil {
		return call, extra, err
	}
	_, extra, err = r.untilEmbedded(mark, started, receipt.MemoryID, extra)
	return call, extra, err
}

// scalePrepareSave saves a new memory and waits for its vector and an idle
// Store, so the measured recall is the first one at the new generation.
func scalePrepareSave(r *scaleRun, rep int) error {
	_, _, err := scaleSave(r, 100+rep)
	return err
}

func scaleBool(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
