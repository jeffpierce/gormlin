//go:build palacescale

package palace_test

// TestPalaceScale is the Palace scale observer (gormlin_bugs:580). It builds
// a seeded Pokedex-like database per N, then times every listed operation on
// a fresh copy through the real Store and services, and writes a table and a
// JSON result under <root>\<commit>\. Run it with -tags palacescale and
// GORMLIN_PALACE_SCALE=1; see scaleConfigFromEnv for the knobs.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
)

func TestPalaceScale(t *testing.T) {
	if os.Getenv("GORMLIN_PALACE_SCALE") != "1" {
		t.Skip("Palace scale harness: set GORMLIN_PALACE_SCALE=1 to run it (minutes to an hour; writes under the scale root)")
	}
	cfg, err := scaleConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{cfg.outDir, cfg.seedRoot, cfg.workRoot} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	emb := startScaleEmbedder(cfg.latency)
	defer emb.server.Close()
	stamp := time.Now().UTC().Format("20060102T150405Z")
	res := &scaleResult{Commit: cfg.commit, Dirty: cfg.dirty, GoVersion: runtime.Version(), GOOS: runtime.GOOS, CPUs: runtime.NumCPU(),
		Started: time.Now().UTC().Format(time.RFC3339), EmbedLatencyMS: ms64(cfg.latency), Priority: scaleLowerPriority(),
		Reps: cfg.reps, OpBudgetS: cfg.budget.Seconds(), IndexK: cfg.indexK, IndexBudgetS: cfg.indexBudget.Seconds()}
	resultPath := filepath.Join(cfg.outDir, "result-"+stamp+".json")
	scalef("palacescale: commit %s dirty=%v N=%v reps=%d budget=%s out=%s", cfg.commit, cfg.dirty, cfg.ns, cfg.reps, cfg.budget, resultPath)
	for _, n := range cfg.ns {
		seed, err := ensureScaleSeed(cfg, emb, n)
		if err != nil {
			t.Fatal(err)
		}
		res.Seeds = append(res.Seeds, seed)
		scalef("seed N=%d: %s gob=%.1f MB wal=%d B memories=%d edges=%d reused=%v build=%.0f ms", n, seed.Dir, mb(seed.GobBytes), seed.WalBytes, seed.Memories, seed.EdgeRows, seed.Reused, seed.BuildMS)
		logFile, err := os.Create(filepath.Join(cfg.outDir, fmt.Sprintf("palace-N%d-%s.jsonl", n, stamp)))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.wants("open") || cfg.wants("open_written") || cfg.wants("recover_at_boot") {
			res.Ops = append(res.Ops, scaleProfiled(cfg, res, stamp, "boot", n, func() []scaleOpResult { return runScaleBoot(cfg, emb, seed, logFile) })...)
		}
		for _, op := range scaleSessionOps {
			if cfg.wants(op.name) {
				res.Ops = append(res.Ops, runScaleSessionOp(cfg, emb, seed, op, logFile, res, stamp))
				writeScaleResult(resultPath, res)
			}
		}
		if scaleWantsAny(cfg, scaleWarmOps) {
			res.Ops = append(res.Ops, runScaleWarmGroup(cfg, emb, seed, logFile, res, stamp)...)
			writeScaleResult(resultPath, res)
		}
		if cfg.wants("close_multi") || cfg.wants("close_multi_unopened") {
			res.Ops = append(res.Ops, scaleProfiled(cfg, res, stamp, "close_multi", n, func() []scaleOpResult { return runScaleCloseMulti(cfg, emb, seed, logFile) })...)
			writeScaleResult(resultPath, res)
		}
		if cfg.wants("open_after_session") || cfg.wants("close_after_write") || cfg.wants("recover_after_session") {
			res.Ops = append(res.Ops, scaleProfiled(cfg, res, stamp, "after_session", n, func() []scaleOpResult { return runScaleAfterSession(cfg, emb, seed, logFile) })...)
		}
		if cfg.wants("index_run") {
			res.Ops = append(res.Ops, runScaleIndex(cfg, emb, seed, logFile))
		}
		logFile.Close()
		writeScaleResult(resultPath, res)
	}
	res.Finished = time.Now().UTC().Format(time.RFC3339)
	table := scaleTables(res)
	fmt.Print(table)
	_ = os.WriteFile(filepath.Join(cfg.outDir, "table-"+stamp+".txt"), []byte(table), 0o600)
	writeScaleResult(resultPath, res)
	scalef("palacescale: wrote %s", resultPath)
}

// scaleProfiled runs a lifecycle group (boot, close_multi, after_session)
// under the CPU profiler at profileN. The profile covers the whole group,
// its untimed setup (seed copies, session opens, the writes before Close)
// included; PROFILE_OPS names a group by that name.
func scaleProfiled(cfg scaleConfig, res *scaleResult, stamp, group string, n int, run func() []scaleOpResult) []scaleOpResult {
	if n != cfg.profileN || !cfg.profiles(group) {
		return run()
	}
	path := filepath.Join(cfg.outDir, fmt.Sprintf("cpu-%s-N%d-%s.pprof", group, n, stamp))
	profile, err := os.Create(path)
	if err != nil || pprof.StartCPUProfile(profile) != nil {
		if profile != nil {
			profile.Close()
		}
		return run()
	}
	out := run()
	pprof.StopCPUProfile()
	profile.Close()
	res.Profiles = append(res.Profiles, scaleProfileFile{Op: group, N: n, File: path})
	scaleProfileTop(&res.Profiles[len(res.Profiles)-1])
	return out
}

func scalef(format string, args ...any) {
	fmt.Printf("%s %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
}

// runScaleSessionOp times one operation on its own fresh copy.
func runScaleSessionOp(cfg scaleConfig, emb *scaleEmbedder, seed scaleSeed, op scaleOp, logFile *os.File, res *scaleResult, stamp string) scaleOpResult {
	sess, err := openScaleSession(cfg, emb, seed, fmt.Sprintf("%s-N%d", op.name, seed.N), logFile)
	if err != nil {
		scalef("  %s N=%d: session failed: %v", op.name, seed.N, err)
		return scaleOpResult{Op: op.name, What: op.what, N: seed.N, Error: err.Error()}
	}
	defer sess.close()
	return measureScaleOp(cfg, sess, seed.N, op, res, stamp)
}

// measureScaleOp times op on sess rep by rep, until cfg.reps (or the op's
// own cap) or the op budget (at least two reps unless one rep exceeds ten
// minutes). A prepare step, if the op has one, runs before each rep, outside
// the sample. At profileN every profiled op runs under the CPU profiler.
func measureScaleOp(cfg scaleConfig, sess *scaleSession, n int, op scaleOp, res *scaleResult, stamp string) scaleOpResult {
	out := scaleOpResult{Op: op.name, What: op.what, N: n}
	run := &scaleRun{cfg: cfg, n: n, sess: sess}
	reps := cfg.reps
	if limit := scaleOpMaxReps[op.name]; limit > 0 {
		reps = min(reps, limit)
	}
	var profile *os.File
	var err error
	if n == cfg.profileN && cfg.profiles(op.name) {
		path := filepath.Join(cfg.outDir, fmt.Sprintf("cpu-%s-N%d-%s.pprof", op.name, n, stamp))
		if profile, err = os.Create(path); err == nil && pprof.StartCPUProfile(profile) == nil {
			res.Profiles = append(res.Profiles, scaleProfileFile{Op: op.name, N: n, File: path})
		} else if profile != nil {
			profile.Close()
			profile = nil
		}
	}
	started := time.Now()
	for rep := 0; rep < reps; rep++ {
		sess.waitIdle(cfg.waitTimeout)
		var sample scaleSample
		if prepare := scaleOpPrepare[op.name]; prepare != nil {
			if err := prepare(run, rep); err != nil {
				sample.Error = "prepare: " + err.Error()
			}
			sess.waitIdle(cfg.waitTimeout)
		}
		if sample.Error == "" {
			sample = scaleMeasure(sess.store, func() (float64, map[string]float64, error) { return op.run(run, rep) })
		}
		out.Samples = append(out.Samples, sample)
		scalef("  %s N=%d rep %d: %.1f ms lock_max=%.1f ms read=%.1f MB write=%.1f MB alloc=%.1f MB %s %v", op.name, n, rep,
			sample.MS, sample.LockMaxMS, mb(int64(sample.ReadBytes)), mb(int64(sample.WriteBytes)), mb(int64(sample.AllocBytes)), sample.Error, sample.Extra)
		elapsed := time.Since(started)
		if (rep >= 1 && elapsed > cfg.budget) || (rep == 0 && elapsed > 10*time.Minute) {
			out.Note = fmt.Sprintf("stopped after %d reps: %.0f s spent, op budget %.0f s", rep+1, elapsed.Seconds(), cfg.budget.Seconds())
			break
		}
	}
	if profile != nil {
		pprof.StopCPUProfile()
		profile.Close()
		scaleProfileTop(&res.Profiles[len(res.Profiles)-1])
	}
	out.summarize()
	return out
}

// runScaleBoot times Store.Open on fresh copies: "open" keeps the seed's
// file times (a cleanly closed Palace), "open_written" gives every file a new
// time (the boot after a session that wrote: the citation sweep reads the
// written databases). recover_at_boot is NewIndexService's boot scan after
// the idle open, as headless.go builds it.
func runScaleBoot(cfg scaleConfig, emb *scaleEmbedder, seed scaleSeed, logFile *os.File) []scaleOpResult {
	open := scaleOpResult{Op: "open", What: "palace.Open on a cleanly closed copy (OS cache warm)", N: seed.N}
	written := scaleOpResult{Op: "open_written", What: "palace.Open after a session wrote (citation sweep)", N: seed.N}
	recover := scaleOpResult{Op: "recover_at_boot", What: "NewIndexService boot recovery scan after open", N: seed.N}
	reps := min(cfg.reps, 5)
	for rep := range reps {
		for _, target := range []*scaleOpResult{&open, &written} {
			dir, err := copyScaleSeed(seed.Dir, cfg.workRoot, fmt.Sprintf("%s-N%d", target.Op, seed.N), target == &open)
			if err != nil {
				target.Error = err.Error()
				continue
			}
			log := scaleLogger(logFile, &scaleWatch{})
			var store *palace.Store
			sample := scaleMeasure(nil, func() (float64, map[string]float64, error) {
				var openErr error
				store, openErr = palace.Open(context.Background(), dir, scalePersonal, log)
				return 0, nil, openErr
			})
			target.Samples = append(target.Samples, sample)
			if store != nil && target == &open {
				store.ConfigureEmbedding(emb.config())
				var index *palace.IndexService
				recover.Samples = append(recover.Samples, scaleMeasure(store, func() (float64, map[string]float64, error) {
					index = palace.NewIndexService(context.Background(), store)
					return 0, nil, nil
				}))
				_ = index.Close()
			}
			if store != nil {
				_ = store.Close()
			}
			_ = os.RemoveAll(dir)
			scalef("  %s N=%d rep %d: %.1f ms read=%.1f MB", target.Op, seed.N, rep, sample.MS, mb(int64(sample.ReadBytes)))
		}
	}
	open.summarize()
	written.summarize()
	recover.summarize()
	return []scaleOpResult{open, written, recover}
}

func runScaleIndex(cfg scaleConfig, emb *scaleEmbedder, seed scaleSeed, logFile *os.File) scaleOpResult {
	out := scaleOpResult{Op: "index_run", What: fmt.Sprintf("IndexService run, mode missing, over K=%d memories: per-memory gap; total in extra", cfg.indexK), N: seed.N}
	sess, err := openScaleSession(cfg, emb, seed, fmt.Sprintf("index-N%d", seed.N), logFile)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	defer sess.close()
	samples, extra, err := scaleIndexRun(&scaleRun{cfg: cfg, n: seed.N, sess: sess})
	out.Samples, out.Extra = samples, extra
	if err != nil {
		out.Error = err.Error()
	}
	out.Note = "samples are gaps between vector commits; I/O, alloc and GCs are run totals / memories embedded"
	if extra["stopped"] == 1 {
		out.Note += fmt.Sprintf("; stopped by the %.0f s index budget after %.0f of %.0f memories, projected_total_ms extrapolates", cfg.indexBudget.Seconds(), extra["completed"], extra["k"])
	}
	scalef("  index_run N=%d: total %.0f ms, %v of %v memories, projected %.0f ms", seed.N, extra["total_ms"], extra["completed"], extra["k"], extra["projected_total_ms"])
	out.summarize()
	return out
}
