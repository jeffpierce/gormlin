//go:build palacescale

package palace_test

// scale_ops: the measured operations, each one real call into the product.
// Pokedex row i is memory id i+1 (rows 0 and 1 were saved first).

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type scaleOpFunc func(r *scaleRun, rep int) (float64, map[string]float64, error)

type scaleOp struct {
	name, what string
	run        scaleOpFunc
}

// scaleRun is what an operation needs for one N.
type scaleRun struct {
	cfg  scaleConfig
	n    int
	sess *scaleSession
}

var scaleSessionOps = []scaleOp{
	{"get", "Store.ReadMemory one memory (palace_memory get)", scaleGet},
	{"save", "MutateMemory save of a new memory until its auto-embed vector is stored", scaleSave},
	{"edit", "MutateMemory edit (one search/replace) until the call returns", scaleEdit},
	{"embed", "Store.EmbedMemory operator embed of a stored memory", scaleEmbed},
	{"recall_single", "RecallService.RecallSingle over pokedex", scaleRecallSingle},
	{"recall_many", "RecallService.RecallMany over scale_personal+pokedex", scaleRecallMany},
	{"whiff_turn", "palacecontext PreparePalaceTurnContext: prompt + previous turn, agent profile routing", scaleWhiffTurn},
	{"bootstrap", "BootstrapService.Bootstrap profile scale (project role = pokedex)", scaleBootstrap},
	{"graph_link", "Store.MutateGraph link of two seeded memories (palace_graph link)", scaleGraphLink},
	{"graph_unlink", "Store.MutateGraph unlink of one seeded edge (palace_graph unlink)", scaleGraphUnlink},
}

// scaleTarget is a seeded memory id for rep, spread over the database.
func scaleTarget(n, rep, stride int) int64 { return int64(3 + (rep*stride+17)%(n-2)) }

func scaleGet(r *scaleRun, rep int) (float64, map[string]float64, error) {
	_, err := r.sess.store.ReadMemory(context.Background(), scaleDB, scaleTarget(r.n, rep, 104729))
	return 0, nil, err
}

func scaleSave(r *scaleRun, rep int) (float64, map[string]float64, error) {
	e := scaleRow(r.cfg.seed, r.n+rep) // a row past the seed: new text
	op := fmt.Sprintf("scale-save-%d-%d", r.n, rep)
	mark, started := r.sess.watch.mark(), time.Now()
	receipt, err := r.sess.store.MutateMemory(scaleWriter(op), seam.PalaceMemoryMutation{CommandID: op, Database: scaleDB, Action: "save",
		Memory: seam.PalaceMemory{MemoryType: e.Row.MemoryType, Subject: e.Row.Subject, Content: e.Row.Content, Keywords: e.Row.Keywords, Tags: e.Row.Tags}})
	extra := map[string]float64{"call_ms": msSince(started)}
	if err != nil {
		return 0, extra, err
	}
	return r.untilEmbedded(mark, started, receipt.Memory.ID, extra)
}

func scaleEdit(r *scaleRun, rep int) (float64, map[string]float64, error) {
	id := scaleTarget(r.n, rep, 7919)
	marker := fmt.Sprintf("(National Dex #%05d)", id-1)
	replace := fmt.Sprintf("(National Dex #%05d, revised %d)", id-1, rep)
	op := fmt.Sprintf("scale-edit-%d-%d", r.n, rep)
	mark, started := r.sess.watch.mark(), time.Now()
	_, err := r.sess.store.MutateMemory(scaleWriter(op), seam.PalaceMemoryMutation{CommandID: op, Database: scaleDB, Action: "edit",
		Memory: seam.PalaceMemory{ID: id}, Edits: []seam.PalaceMemoryEdit{{Search: marker, Replace: &replace}}})
	call := msSince(started)
	extra := map[string]float64{"call_ms": call}
	if err != nil {
		return call, extra, err
	}
	_, extra, err = r.untilEmbedded(mark, started, id, extra)
	return call, extra, err
}

// untilEmbedded waits for the automatic embedding a save or edit queued: the
// vector's commit receipt, the job's settle receipt, then an idle Store. The
// primary time is the vector commit; the rest is in extra.
func (r *scaleRun) untilEmbedded(mark int, started time.Time, id int64, extra map[string]float64) (float64, map[string]float64, error) {
	vector, ok := r.sess.watch.waitFor(mark, scaleMsgEmbed, id, "applied", r.cfg.waitTimeout)
	if !ok {
		return 0, extra, errors.New("no 'palace semantic embed' applied receipt for the queued automatic embedding")
	}
	extra["vector_ms"] = ms64(vector.at.Sub(started))
	if settled, ok := r.sess.watch.waitFor(mark, scaleMsgAuto, id, "indexed", r.cfg.waitTimeout); ok {
		extra["indexed_ms"] = ms64(settled.at.Sub(started))
	}
	if !r.sess.waitIdle(r.cfg.waitTimeout) {
		return extra["vector_ms"], extra, errors.New("store did not go idle after the automatic embedding")
	}
	extra["idle_ms"] = msSince(started)
	return extra["vector_ms"], extra, nil
}

func scaleEmbed(r *scaleRun, rep int) (float64, map[string]float64, error) {
	op := fmt.Sprintf("scale-embed-%d-%d", r.n, rep)
	_, err := r.sess.store.EmbedMemory(scaleWriter(op), seam.PalaceEmbedRequest{CommandID: op, Database: scaleDB, MemoryID: scaleTarget(r.n, rep, 31337)})
	return 0, nil, err
}

func scaleRecallSingle(r *scaleRun, rep int) (float64, map[string]float64, error) {
	query, _, _ := scaleQuery(r.cfg.seed, r.n, rep)
	page, err := r.sess.recall.RecallSingle(context.Background(), seam.PalaceRecallSingleRequest{Database: scaleDB, RecallOptions: seam.RecallOptions{Query: query, Limit: 10}})
	return 0, map[string]float64{"results": float64(len(page.Results))}, err
}

func scaleRecallMany(r *scaleRun, rep int) (float64, map[string]float64, error) {
	query, _, _ := scaleQuery(r.cfg.seed, r.n, rep+1000)
	page, err := r.sess.recall.RecallMany(context.Background(), seam.PalaceRecallManyRequest{Databases: []string{scalePersonal, scaleDB}, RecallOptions: seam.RecallOptions{Query: query, Limit: 10}})
	return 0, map[string]float64{"results": float64(len(page.Results))}, err
}

func scaleWhiffTurn(r *scaleRun, rep int) (float64, map[string]float64, error) {
	query, user, assistant := scaleQuery(r.cfg.seed, r.n, rep+2000)
	out, err := r.sess.turn.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
		ConversationID: seam.OpaqueID(fmt.Sprintf("scale-turn-%d-%d", r.n, rep)), StandingAgentID: scaleAgent, Database: scalePersonal,
		WorkspaceRoot: r.sess.workspace, Prompt: query,
		Previous: seam.PalacePreviousTurn{Source: seam.PalacePreviousSourceTurn, User: user, Assistant: assistant}})
	return 0, map[string]float64{"whiffs": float64(out.WhiffCount), "previous_turn_whiffs": float64(out.PreviousTurnWhiffCount), "bytes": float64(len(out.Text))}, err
}

func scaleBootstrap(r *scaleRun, rep int) (float64, map[string]float64, error) {
	resp, err := r.sess.boot.Bootstrap(context.Background(), seam.PalaceBootstrapRequest{Profile: scaleProfile})
	return 0, map[string]float64{"project_stubs": float64(len(resp.Project)), "recent_stubs": float64(len(resp.Recent))}, err
}

// scaleIndexRun strips the vectors of K seeded memories (untimed setup), then
// times one real index run in mode "missing" over exactly them: StartIndex to
// the worker's release. Samples are the gaps between consecutive vector
// commits (the first from StartIndex). A run past the index budget is
// stopped through ControlIndex and reported as partial.
func scaleIndexRun(r *scaleRun) ([]scaleSample, map[string]float64, error) {
	k := min(r.cfg.indexK, r.n-2)
	ids := make([]int64, 0, k)
	for j := range k {
		ids = append(ids, int64(3+j*(r.n-2)/k))
	}
	if err := palace.ScaleStripVectors(r.sess.store, scaleDB, ids); err != nil {
		return nil, nil, err
	}
	r.sess.waitIdle(r.cfg.waitTimeout)
	var samples []scaleSample
	extra := map[string]float64{"k": float64(k)}
	whole := scaleMeasure(r.sess.store, func() (float64, map[string]float64, error) {
		mark, started := r.sess.watch.mark(), time.Now()
		run, err := r.sess.index.StartIndex(scaleWriter("scale-index"), seam.PalaceIndexStart{CommandID: fmt.Sprintf("scale-index-%d", r.n),
			Database: scaleDB, Archive: seam.PalaceArchiveActive, Mode: seam.PalaceIndexModeMissing})
		if err != nil {
			return 0, nil, err
		}
		extra["start_call_ms"], extra["targets"] = msSince(started), float64(run.Total)
		for !palace.ScaleIndexIdle(r.sess.index) {
			if time.Since(started) > r.cfg.indexBudget && extra["stopped"] == 0 {
				extra["stopped"] = 1
				_, _ = r.sess.index.ControlIndex(scaleWriter("scale-index-stop"), seam.PalaceIndexControl{CommandID: "scale-index-stop",
					Database: scaleDB, RunID: run.RunID, Action: seam.PalaceIndexStop})
			}
			time.Sleep(50 * time.Millisecond)
		}
		total := msSince(started)
		previous := started
		for _, ev := range r.sess.watch.since(mark, scaleMsgEmbed, "applied") {
			samples = append(samples, scaleSample{MS: ms64(ev.at.Sub(previous))})
			previous = ev.at
		}
		extra["total_ms"], extra["completed"] = total, float64(len(samples))
		if len(samples) > 0 {
			extra["projected_total_ms"] = total / float64(len(samples)) * float64(k)
		}
		return total, nil, nil
	})
	extra["lock_max_wait_ms"], extra["lock_blocked_ms"] = whole.LockMaxMS, whole.LockSumMS
	extra["read_bytes"], extra["write_bytes"], extra["alloc_bytes"] = float64(whole.ReadBytes), float64(whole.WriteBytes), float64(whole.AllocBytes)
	// Per-memory I/O, allocation and GCs are the run's totals over the
	// memories it embedded; the lock figure is the run's longest wait.
	if done := uint64(len(samples)); done > 0 {
		for i := range samples {
			samples[i].LockMeasured, samples[i].LockMaxMS, samples[i].IOMeasured = true, whole.LockMaxMS, whole.IOMeasured
			samples[i].ReadBytes, samples[i].WriteBytes, samples[i].AllocBytes = whole.ReadBytes/done, whole.WriteBytes/done, whole.AllocBytes/done
			samples[i].GCs, samples[i].PeakWS = whole.GCs/uint32(done), whole.PeakWS
		}
	}
	if whole.Error != "" {
		return samples, extra, errors.New(whole.Error)
	}
	return samples, extra, nil
}
