//go:build palacescale

package palace_test

// scale_lifecycle: the Store's own lifetime at size.
//
// close_multi: Store.Close over a Palace of five full-size databases (pokedex
// plus multi_1..multi_4, each a product-written copy of pokedex). The session
// opens and embeds into pokedex and multi_1 (state frames Close must fold,
// store_close_checkpoint.go); multi_2..multi_4 are not written. In close_multi
// the boot recovery scan ran (NewIndexService; the windowed app runs it after
// its first window), which loads every database; in close_multi_unopened it
// did not (NewIndexServiceDeferred), so multi_2..multi_4 were never opened this
// session and Close reads their journals from disk. Each sample's extra holds
// the loaded and catalogued database counts observed just before Close. The
// index service closes first, untimed, as closePalaceOwners orders it.
//
// open_after_session: a real session writes (a save and an edit with their
// automatic embeddings, a graph link, an operator embed); its Store.Close is
// close_after_write; then palace.Open of that directory is open_after_session
// and NewIndexService's boot scan is recover_after_session.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const scaleMultiDatabases = 4

func runScaleCloseMulti(cfg scaleConfig, emb *scaleEmbedder, seed scaleSeed, logFile *os.File) []scaleOpResult {
	scanned := scaleOpResult{Op: "close_multi", N: seed.N, What: fmt.Sprintf("Store.Close, %d databases of N memories: 2 embedded into this session, the rest loaded by the boot recovery scan",
		scaleMultiDatabases+1)}
	unopened := scaleOpResult{Op: "close_multi_unopened", N: seed.N, What: fmt.Sprintf("Store.Close, %d databases of N memories: 2 embedded into this session, %d never opened (boot scan deferred)",
		scaleMultiDatabases+1, scaleMultiDatabases-1)}
	base, err := buildScaleMultiBase(cfg, seed)
	if err != nil {
		scanned.Error, unopened.Error = err.Error(), err.Error()
		return []scaleOpResult{scanned, unopened}
	}
	defer os.RemoveAll(base.Dir)
	for rep := range min(cfg.reps, 5) {
		for _, target := range []*scaleOpResult{&scanned, &unopened} {
			sample, err := scaleCloseMultiRep(cfg, emb, base, logFile, rep, target == &unopened)
			if err != nil {
				sample.Error = err.Error()
			}
			target.Samples = append(target.Samples, sample)
			scalef("  %s N=%d rep %d: %.1f ms lock_max=%.1f ms read=%.1f MB write=%.1f MB %s %v", target.Op, seed.N, rep, sample.MS,
				sample.LockMaxMS, mb(int64(sample.ReadBytes)), mb(int64(sample.WriteBytes)), sample.Error, sample.Extra)
		}
	}
	scanned.summarize()
	unopened.summarize()
	return []scaleOpResult{scanned, unopened}
}

func scaleCloseMultiRep(cfg scaleConfig, emb *scaleEmbedder, base scaleSeed, logFile *os.File, rep int, deferBoot bool) (scaleSample, error) {
	sess, err := openScaleSessionWith(cfg, emb, base, fmt.Sprintf("close-multi-N%d", base.N), logFile, deferBoot)
	if err != nil {
		return scaleSample{}, err
	}
	defer os.RemoveAll(sess.dir)
	for _, database := range []string{scaleDB, "multi_1"} {
		op := fmt.Sprintf("scale-close-embed-%s-%d", database, rep)
		if _, err := sess.store.EmbedMemory(scaleWriter(op), seam.PalaceEmbedRequest{CommandID: op, Database: database,
			MemoryID: scaleTarget(base.N, rep, 811)}); err != nil {
			return scaleSample{}, errors.Join(err, sess.index.Close(), sess.store.Close())
		}
	}
	sess.waitIdle(cfg.waitTimeout)
	if err := sess.index.Close(); err != nil {
		return scaleSample{}, errors.Join(err, sess.store.Close())
	}
	loaded, catalogued := palace.ScaleLoaded(sess.store)
	extra := map[string]float64{"loaded_databases": float64(loaded), "catalogued_databases": float64(catalogued)}
	return scaleMeasure(sess.store, func() (float64, map[string]float64, error) { return 0, extra, sess.store.Close() }), nil
}

// buildScaleMultiBase copies the seed and adds multi_1..multi_4 as copies of
// pokedex, then reopens and closes once so the citation sweep settles, as a
// cleanly closed app leaves it. Setup, untimed.
func buildScaleMultiBase(cfg scaleConfig, seed scaleSeed) (scaleSeed, error) {
	dir, err := copyScaleSeed(seed.Dir, cfg.workRoot, fmt.Sprintf("multi-base-N%d", seed.N), true)
	if err != nil {
		return seed, err
	}
	ctx, quiet := context.Background(), slog.New(slog.DiscardHandler)
	store, err := palace.Open(ctx, dir, scalePersonal, quiet)
	if err != nil {
		return seed, err
	}
	for i := 1; i <= scaleMultiDatabases; i++ {
		name := fmt.Sprintf("multi_%d", i)
		if _, err = store.CreateDatabase(scaleWriter("scale-multi-"+name), seam.PalaceDatabaseCreate{CommandID: "scale-multi-" + name, Name: name}); err == nil {
			err = palace.ScaleCloneDatabase(store, scaleDB, name)
		}
		if err != nil {
			return seed, errors.Join(err, store.Close())
		}
	}
	if err := store.Close(); err != nil {
		return seed, err
	}
	settle, err := palace.Open(ctx, dir, scalePersonal, quiet)
	if err != nil {
		return seed, err
	}
	base := seed
	base.Dir, base.DirBytes = dir, dirSize(dir)
	scalef("  close_multi N=%d: base %s, %.1f MB", seed.N, dir, mb(base.DirBytes))
	return base, settle.Close()
}

func runScaleAfterSession(cfg scaleConfig, emb *scaleEmbedder, seed scaleSeed, logFile *os.File) []scaleOpResult {
	closed := scaleOpResult{Op: "close_after_write", N: seed.N, What: "Store.Close after a session wrote (save, edit, link, embed)"}
	opened := scaleOpResult{Op: "open_after_session", N: seed.N, What: "palace.Open of the Palace that session closed"}
	recover := scaleOpResult{Op: "recover_after_session", N: seed.N, What: "NewIndexService boot scan after that open"}
	for rep := range min(cfg.reps, 5) {
		samples, err := scaleAfterSessionRep(cfg, emb, seed, logFile, rep)
		for i, target := range []*scaleOpResult{&closed, &opened, &recover} {
			if i < len(samples) {
				target.Samples = append(target.Samples, samples[i])
			}
		}
		if err != nil {
			closed.Error = err.Error()
		}
		for i, s := range samples {
			scalef("  %s N=%d rep %d: %.1f ms lock_max=%.1f ms read=%.1f MB write=%.1f MB %s", []string{closed.Op, opened.Op, recover.Op}[i],
				seed.N, rep, s.MS, s.LockMaxMS, mb(int64(s.ReadBytes)), mb(int64(s.WriteBytes)), s.Error)
		}
	}
	closed.summarize()
	opened.summarize()
	recover.summarize()
	return []scaleOpResult{closed, opened, recover}
}

func scaleAfterSessionRep(cfg scaleConfig, emb *scaleEmbedder, seed scaleSeed, logFile *os.File, rep int) ([]scaleSample, error) {
	sess, err := openScaleSession(cfg, emb, seed, fmt.Sprintf("after-session-N%d", seed.N), logFile)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(sess.dir)
	run := &scaleRun{cfg: cfg, n: seed.N, sess: sess}
	_, _, err = scaleSave(run, 700+rep)
	if err == nil {
		_, _, err = scaleEdit(run, 700+rep)
	}
	if err == nil {
		_, _, err = scaleGraphLink(run, 700+rep)
	}
	if err == nil {
		_, _, err = scaleEmbed(run, 700+rep)
	}
	sess.waitIdle(cfg.waitTimeout)
	if closeErr := sess.index.Close(); err != nil || closeErr != nil {
		return nil, errors.Join(err, closeErr, sess.store.Close())
	}
	closeSample := scaleMeasure(sess.store, func() (float64, map[string]float64, error) { return 0, nil, sess.store.Close() })
	log := scaleLogger(logFile, &scaleWatch{})
	var store *palace.Store
	openSample := scaleMeasure(nil, func() (float64, map[string]float64, error) {
		var openErr error
		store, openErr = palace.Open(context.Background(), sess.dir, scalePersonal, log)
		return 0, nil, openErr
	})
	if store == nil {
		return []scaleSample{closeSample, openSample}, nil
	}
	store.ConfigureEmbedding(emb.config())
	var index *palace.IndexService
	recoverSample := scaleMeasure(store, func() (float64, map[string]float64, error) {
		index = palace.NewIndexService(context.Background(), store)
		return 0, nil, nil
	})
	return []scaleSample{closeSample, openSample, recoverSample}, errors.Join(index.Close(), store.Close())
}
