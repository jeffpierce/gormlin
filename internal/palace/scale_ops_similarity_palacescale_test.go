//go:build palacescale

package palace_test

// scale_ops_similarity: one session per N in which the similarity state gets
// built, as it does in the app the first time anyone reads similarity
// neighbors or the graph (palace_graph query/context/expand all read derived
// "similar" edges, similarity_derived_edges.go). similarity_cold times the
// first read of a session (Discard, which also drops the saved copy, then the
// app's read): since gormlin_bugs:580 the build runs in the background
// (similarity_async.go), so the sample is the read's own latency, and the
// extras say what it answered (answered_ready, degraded), when the background
// build made the state ready (ready_ms from the read) and how long the build
// took (full_rebuild_ms). graph_query_cold is the same reached from a graph
// read after an untimed Discard. similarity_restart is an app restart on the
// same files (Close saves the projection; open; the first read adopts the
// saved copy). The reads after it run on the built state; the two writes then
// time the write hook's catch-up (similarity_write_hook.go ->
// similarity_maintain.go) until the state is current at the Store's
// Generation again. Reads go before writes.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var scaleWarmOps = []scaleOp{
	{"similarity_cold", "first similarity read of a session (nothing built, no saved copy): the read's latency; the build runs in the background (ready_ms, full_rebuild_ms)", scaleSimilarityCold},
	{"graph_query_cold", "first graph read of a session (nothing built, no saved copy): Store.QueryGraph's latency; the build runs in the background (ready_ms, full_rebuild_ms)", scaleGraphQueryCold},
	{"similarity_restart", "first similarity read after an app restart (Close saved the projection, open on the same files): adopts the saved copy", scaleSimilarityRestart},
	{"similarity_neighbors", "similarity neighbors read (stamped, the tool default) on the built state", scaleSimilarityNeighbors},
	{"graph_query", "Store.QueryGraph both directions: stored rows plus derived similar edges", scaleGraphQuery},
	{"graph_context", "GraphContextService.GraphContext depth 2 summary, derived similar edges included", scaleGraphContext},
	{"graph_expand", "GraphContextService.ExpandGraph fanout 5, visited 30, derived similar edges included", scaleGraphExpand},
	{"save_warm", "MutateMemory save with similarity built: until the vector is stored and the write hook's catch-up is current", scaleSaveWarm},
	{"graph_link_warm", "MutateGraph link with similarity built: until the write hook's catch-up is current", scaleLinkWarm},
}

func scaleWantsAny(cfg scaleConfig, ops []scaleOp) bool {
	for _, op := range ops {
		if cfg.wants(op.name) {
			return true
		}
	}
	return false
}

func runScaleWarmGroup(cfg scaleConfig, emb *scaleEmbedder, seed scaleSeed, logFile *os.File, res *scaleResult, stamp string) []scaleOpResult {
	var out []scaleOpResult
	sess, err := openScaleSession(cfg, emb, seed, fmt.Sprintf("warm-N%d", seed.N), logFile)
	if err != nil {
		scalef("  warm group N=%d: session failed: %v", seed.N, err)
		return append(out, scaleOpResult{Op: "similarity_cold", N: seed.N, Error: err.Error()})
	}
	defer sess.close()
	for _, op := range scaleWarmOps {
		if !cfg.wants(op.name) {
			continue
		}
		if op.name != "similarity_cold" && op.name != "graph_query_cold" {
			// untimed: the state the warm ops read must already be built
			started := time.Now()
			if _, err := sess.surf.similarityNeighbors(context.Background(), seam.PalaceSimilarityNeighborsRequest{Database: scaleDB,
				MemoryID: 3, Limit: 10, Freshness: seam.PalaceSimilarityFreshnessCurrent}); err != nil {
				scalef("  warm group N=%d: warm-up read failed: %v", seed.N, err)
			} else if !sess.surf.similarityCurrent(scaleDB, cfg.waitTimeout) {
				scalef("  warm group N=%d: the state did not become ready before %s", seed.N, op.name)
			} else if ms := msSince(started); ms > 1000 {
				scalef("  warm group N=%d: warm-up read and build before %s took %.0f ms", seed.N, op.name, ms)
			}
		}
		out = append(out, measureScaleOp(cfg, sess, seed.N, op, res, stamp))
	}
	return out
}

func (r *scaleRun) neighbors(id int64, freshness seam.PalaceSimilarityFreshness) (seam.PalaceSimilarityNeighborsReply, error) {
	return r.sess.surf.similarityNeighbors(context.Background(), seam.PalaceSimilarityNeighborsRequest{Database: scaleDB,
		MemoryID: id, Limit: 20, Freshness: freshness})
}

func scaleSimilarityCold(r *scaleRun, rep int) (float64, map[string]float64, error) {
	r.sess.surf.similarity.Discard(scaleDB)
	mark, started := r.sess.watch.mark(), time.Now()
	reply, err := r.neighbors(scaleTarget(r.n, rep, 1201), seam.PalaceSimilarityFreshnessStamped)
	readMS := msSince(started)
	extra := map[string]float64{"neighbors": float64(len(reply.Records)), "answered_ready": scaleBool(reply.State == "ready"),
		"degraded": scaleBool(reply.Degradation != nil)}
	if err != nil {
		return readMS, extra, err
	}
	return readMS, extra, r.untilReady(mark, started, extra)
}

// untilReady waits for the background build to make the state current and
// records ready_ms (from the read) plus the similarity receipts.
func (r *scaleRun) untilReady(mark int, started time.Time, extra map[string]float64) error {
	deadline := time.Now().Add(10 * time.Minute)
	for !r.sess.surf.similarityCurrent(scaleDB, 50*time.Millisecond) {
		if time.Now().After(deadline) {
			return errors.New("the background build never made the similarity state current")
		}
		time.Sleep(20 * time.Millisecond) // empty while the build runs
	}
	extra["ready_ms"] = msSince(started)
	r.hookExtra(mark, extra)
	return nil
}

// scaleSimilarityRestart restarts the app on the session's files (untimed
// Close and open; close_ms is the Close, which saves the projection) and
// times the first similarity read after it.
func scaleSimilarityRestart(r *scaleRun, rep int) (float64, map[string]float64, error) {
	closeMS, err := r.sess.reopen(r.cfg)
	if err != nil {
		return 0, nil, err
	}
	mark, started := r.sess.watch.mark(), time.Now()
	reply, err := r.neighbors(scaleTarget(r.n, rep, 1409), seam.PalaceSimilarityFreshnessStamped)
	readMS := msSince(started)
	extra := map[string]float64{"close_ms": closeMS, "neighbors": float64(len(reply.Records)),
		"answered_ready": scaleBool(reply.State == "ready"), "degraded": scaleBool(reply.Degradation != nil)}
	for _, ev := range r.sess.watch.since(mark, scaleMsgSim, "saved_exact") {
		extra["saved_exact"]++
		extra["load_ms"] = ev.ms
	}
	if err == nil {
		err = r.untilReady(mark, started, extra)
	}
	return readMS, extra, err
}
func scaleSimilarityNeighbors(r *scaleRun, rep int) (float64, map[string]float64, error) {
	reply, err := r.neighbors(scaleTarget(r.n, rep, 1601), seam.PalaceSimilarityFreshnessStamped)
	return 0, map[string]float64{"neighbors": float64(len(reply.Records))}, err
}

func scaleGraphQuery(r *scaleRun, rep int) (float64, map[string]float64, error) {
	page, err := r.sess.store.QueryGraph(context.Background(), seam.PalaceGraphQuery{Database: scaleDB,
		MemoryID: scaleTarget(r.n, rep, 2003), Direction: "both", Limit: 25})
	return 0, map[string]float64{"edges": float64(len(page.Edges)), "derived": float64(len(page.DerivedEdges)),
		"derived_ready": scaleBool(page.DerivedState == "ready")}, err
}

// scaleGraphQueryCold is scaleGraphQuery plus the similarity receipts it
// caused: a full_rebuilds count of 1 is the observed build.
func scaleGraphQueryCold(r *scaleRun, rep int) (float64, map[string]float64, error) {
	mark, started := r.sess.watch.mark(), time.Now()
	_, extra, err := scaleGraphQuery(r, rep)
	readMS := msSince(started)
	if err != nil {
		return readMS, extra, err
	}
	return readMS, extra, r.untilReady(mark, started, extra)
}

func scaleGraphContext(r *scaleRun, rep int) (float64, map[string]float64, error) {
	reply, err := r.sess.surf.graph.GraphContext(context.Background(), seam.PalaceGraphContextQuery{Database: scaleDB,
		SeedIDs: []int64{scaleTarget(r.n, rep, 2207)}, Depth: 2, Mode: "summary"})
	return 0, map[string]float64{"nodes": float64(len(reply.Nodes)), "total_edges": float64(reply.TotalEdges),
		"derived_ready": scaleBool(reply.SimilarityState == "ready")}, err
}

func scaleGraphExpand(r *scaleRun, rep int) (float64, map[string]float64, error) {
	fanout, visited := 5, 30
	reply, err := r.sess.surf.graph.ExpandGraph(context.Background(), seam.PalaceGraphExpandQuery{Database: scaleDB,
		SeedIDs: []int64{scaleTarget(r.n, rep, 2309)}, Intent: "current", FanoutCap: &fanout, VisitedNodeCap: &visited})
	return 0, map[string]float64{"paths": float64(len(reply.Paths)), "visited": float64(reply.VisitedNodes),
		"derived_ready": scaleBool(reply.SimilarityState == "ready")}, err
}

func scaleSaveWarm(r *scaleRun, rep int) (float64, map[string]float64, error) {
	mark, started := r.sess.watch.mark(), time.Now()
	_, extra, err := scaleSave(r, 500+rep)
	if err != nil {
		return 0, extra, err
	}
	return r.untilSimilarityCurrent(mark, started, extra)
}

func scaleLinkWarm(r *scaleRun, rep int) (float64, map[string]float64, error) {
	source, target := scaleTarget(r.n, rep, 3001), scaleTarget(r.n, rep, 1009)
	if source == target {
		target = scaleTarget(r.n, rep+1, 1009)
	}
	mark, started := r.sess.watch.mark(), time.Now()
	_, extra, err := r.link(fmt.Sprintf("scale-link-warm-%d-%d", r.n, rep), source, target)
	extra["call_ms"] = msSince(started)
	if err != nil {
		return 0, extra, err
	}
	return r.untilSimilarityCurrent(mark, started, extra)
}

// untilSimilarityCurrent waits for the write hook's catch-up to bring the
// built state to the current Generation; the primary time runs from the write.
func (r *scaleRun) untilSimilarityCurrent(mark int, started time.Time, extra map[string]float64) (float64, map[string]float64, error) {
	if !r.sess.surf.similarityCurrent(scaleDB, r.cfg.waitTimeout) {
		return 0, extra, errors.New("the similarity state did not reach the current Generation")
	}
	total := msSince(started)
	r.hookExtra(mark, extra)
	return total, extra, nil
}

// hookExtra adds the similarity receipts logged since mark: incremental
// catch-ups (count, summed and largest duration, most affected sources) and
// full rebuilds (count, summed duration).
func (r *scaleRun) hookExtra(mark int, extra map[string]float64) {
	for _, ev := range r.sess.watch.since(mark, scaleMsgSim, "ok") {
		switch ev.op {
		case "projection_incremental":
			extra["hook_runs"]++
			extra["hook_ms_sum"] += ev.ms
			extra["hook_ms_max"] = max(extra["hook_ms_max"], ev.ms)
			extra["affected_max"] = max(extra["affected_max"], float64(ev.affected))
		case "projection_rebuild":
			extra["full_rebuilds"]++
			extra["full_rebuild_ms"] += ev.ms
		}
	}
}
