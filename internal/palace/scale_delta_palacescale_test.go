//go:build palacescale

package palace_test

// scale_delta: the first recall and the first whiff after a save
// (gormlin_bugs:580, incremental recall corpus). Each rep saves one new
// Pokedex row and waits, untimed, until its automatic embedding is stored and
// the Store is idle; then it times the one call that follows: an explicit
// RecallSingle over pokedex, or a whiff turn routed to it. Rep 0 first warms
// the service with one untimed call, so every timed call finds the corpus the
// generation before the save left behind: what an agent that saves a memory
// every turn meets on its next turn. extra.second_call_ms repeats the call at
// the same generation (the query cost over the corpus the first one left).
// Registered from here so scale_ops keeps its list.

import (
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	scaleSessionOps = append(scaleSessionOps,
		scaleOp{"first_recall_after_save", "RecallSingle over pokedex right after a save and its auto-embed (untimed); the corpus is warm from the generation before", scaleFirstRecallAfterSave},
		scaleOp{"first_whiff_after_save", "whiff turn routed to pokedex right after a save and its auto-embed (untimed); corpora warm from the generation before", scaleFirstWhiffAfterSave})
}

// scaleSaveSettled saves a new row (text past the seed and past scaleSave's
// rows) and waits for its vector and an idle Store.
func scaleSaveSettled(r *scaleRun, rep int, kind string) (float64, error) {
	e := scaleRow(r.cfg.seed, r.n+1000+rep)
	op := fmt.Sprintf("scale-delta-%s-%d-%d", kind, r.n, rep)
	mark, started := r.sess.watch.mark(), time.Now()
	receipt, err := r.sess.store.MutateMemory(scaleWriter(op), seam.PalaceMemoryMutation{CommandID: op, Database: scaleDB, Action: "save",
		Memory: seam.PalaceMemory{MemoryType: e.Row.MemoryType, Subject: e.Row.Subject, Content: e.Row.Content, Keywords: e.Row.Keywords, Tags: e.Row.Tags}})
	if err != nil {
		return 0, err
	}
	_, extra, err := r.untilEmbedded(mark, started, receipt.Memory.ID, map[string]float64{})
	return extra["idle_ms"], err
}

func scaleFirstAfterSave(r *scaleRun, rep int, kind string, call scaleOpFunc) (float64, map[string]float64, error) {
	if rep == 0 {
		if _, _, err := call(r, 0); err != nil {
			return 0, nil, fmt.Errorf("warm-up call: %w", err)
		}
	}
	settled, err := scaleSaveSettled(r, rep, kind)
	if err != nil {
		return 0, nil, err
	}
	started := time.Now()
	_, extra, err := call(r, rep)
	ms := msSince(started)
	if extra == nil {
		extra = map[string]float64{}
	}
	extra["save_until_idle_ms"] = settled
	if ms <= 0 {
		return 0, extra, errors.New("the timed call took no measurable time")
	}
	if err != nil {
		return ms, extra, err
	}
	// The same call again at the same generation: its corpus is the one the
	// timed call left, so this is the query cost over it.
	again := time.Now()
	_, _, err = call(r, rep)
	extra["second_call_ms"] = msSince(again)
	return ms, extra, err
}

func scaleFirstRecallAfterSave(r *scaleRun, rep int) (float64, map[string]float64, error) {
	return scaleFirstAfterSave(r, rep, "recall", scaleRecallSingle)
}

func scaleFirstWhiffAfterSave(r *scaleRun, rep int) (float64, map[string]float64, error) {
	return scaleFirstAfterSave(r, rep, "whiff", scaleWhiffTurn)
}
