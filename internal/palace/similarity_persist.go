package palace

// similarity_persist.go — Gormlin-native. The saved copy of a maintained
// similarity state, so a restart does not pay the build when nothing changed
// (gormlin_bugs:580, jeff:228). It lives in the similarity temporary namespace,
// <palace>/.gormlin-similarity-tmp/saved/<database>.simproj: rebuildable,
// omitted from backups (backup.go), and invisible to earlier builds, whose
// sweep clears only session-* directories. It is never authority: a copy that
// is missing, unreadable, for another cohort or for a wider policy is ignored
// and the state is built. Keyed by database + cohort + policy, it carries the
// generation it was saved at: the same generation is adopted as is; any other
// is diffed by per-vector fingerprint and caught up row by row, or rebuilt
// when too much changed.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const similaritySavedDir = "saved"

func (p *SimilarityProjection) savedPath(database string) string {
	return filepath.Join(p.store.dir, similarityTemporaryDirName, similaritySavedDir, database+".simproj")
}

// saveBuilt writes built's saved copy (atomic replace) and records the
// generation it holds, only while built is still the published state: a
// Discard (which removes the copy under the same saveMu) is never undone by a
// build that finished around it. A failure is a WARN: the next start builds.
func (p *SimilarityProjection) saveBuilt(database string, built *similarityBuilt) {
	p.saveBuiltAt(database, built, true)
}

func (p *SimilarityProjection) saveBuiltAt(database string, built *similarityBuilt, requirePublished bool) {
	if p == nil || p.store == nil || built == nil || built.corpus == nil {
		return
	}
	p.saveMu.Lock()
	defer p.saveMu.Unlock()
	p.mu.Lock()
	published := p.built[database] == built
	p.mu.Unlock()
	if requirePublished && !published {
		return
	}
	started := time.Now()
	data := similarityEncodeSaved(database, built)
	encodeMS := time.Since(started).Milliseconds()
	path := p.savedPath(database)
	err := similarityWriteAtomic(path, data)
	if err != nil {
		p.diagnostic("warn", "projection_save", database, built.generation, started, "failed", err.Error(),
			"path", path, "effect", "the saved copy is not current; the next start loads an older copy or builds again")
		return
	}
	p.mu.Lock()
	built.savedDigest = built.generation.Digest
	p.mu.Unlock()
	p.diagnostic("info", "projection_save", database, built.generation, started, "ok", "",
		"path", path, "bytes", len(data), "sources", len(built.corpus.ids), "records", built.stats.Records,
		"encode_ms", encodeMS, "save_ms", time.Since(started).Milliseconds())
}

func similarityWriteAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := similarityTempCheckDir(dir); err != nil {
		return err
	}
	tmp := path + ".tmp"
	file, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	err = errors.Join(err, file.Sync(), file.Close())
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// removeSaved drops database's saved copy (Discard: the bytes behind the state).
func (p *SimilarityProjection) removeSaved(database string) {
	if p == nil || p.store == nil {
		return
	}
	p.saveMu.Lock()
	defer p.saveMu.Unlock()
	path := p.savedPath(database)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		p.diagnostic("warn", "projection_save", database, Generation{Database: database}, time.Now(), "remove_failed", err.Error(),
			"path", path, "effect", "a discarded state's saved copy stays on disk; its generation and fingerprints still gate its use")
	}
}

// loadSaved adopts database's saved copy when it serves view under cohort and
// policy. It returns nil and the reason when it does not.
func (p *SimilarityProjection) loadSaved(ctx context.Context, job *similarityJob, view View, cohort VectorCohort, policy SimilarityPolicy) (*similarityBuilt, string) {
	database, generation := view.Database(), view.Generation()
	started := time.Now()
	path := p.savedPath(database)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "absent"
	}
	outcome, saved := "", (*similaritySaved)(nil)
	if err != nil {
		outcome = "unreadable"
	} else if saved, err = similarityDecodeSaved(data); err != nil {
		outcome = "corrupt"
	} else if saved.header.Database != database {
		outcome = "other_database"
	} else if !sameVectorCohort(saved.cohort(), cohort) {
		outcome = "cohort_changed"
	} else if !similarityNarrows(saved.policy(), policy) {
		outcome = "policy_widened"
	}
	if outcome != "" {
		cause := ""
		if err != nil {
			cause = err.Error()
		}
		p.diagnostic("info", "projection_load", database, generation, started, outcome, cause,
			"operation_id", job.operationID, "path", path, "bytes", len(data), "effect", "saved copy not used; building")
		return nil, outcome
	}
	built, how, receipt, err := similarityAdoptSaved(ctx, view, cohort, policy, saved)
	if err != nil || built == nil {
		cause := ""
		if err != nil {
			cause = err.Error()
		}
		p.diagnostic("info", "projection_load", database, generation, started, how, cause, "operation_id", job.operationID,
			"path", path, "changed", receipt.changed, "effect", "saved copy not used; building")
		return nil, how
	}
	built.builtAt, built.rebuildMillis = time.Now().UTC(), time.Since(job.started).Milliseconds()
	p.diagnostic("info", "projection_load", database, generation, started, how, "", "operation_id", job.operationID,
		"path", path, "bytes", len(data), "saved_generation_sequence", saved.header.Sequence,
		"saved_generation_digest", projectionDigestPrefix(saved.header.Digest), "sources", len(built.corpus.ids),
		"changed", receipt.changed, "memories", receipt.memories, "rows_scored", receipt.rowsScored,
		"rows_rescanned", receipt.rowsRescanned, "records", built.stats.Records, "load_ms", time.Since(started).Milliseconds())
	return built, how
}

// similarityAdoptSaved turns a saved copy into the state at view.
func similarityAdoptSaved(ctx context.Context, view View, cohort VectorCohort, policy SimilarityPolicy, saved *similaritySaved) (*similarityBuilt, string, similarityDeltaReceipt, error) {
	var receipt similarityDeltaReceipt
	corpus, err := similarityCorpusMaintained(ctx, view, cohort)
	if err != nil {
		return nil, "corpus_failed", receipt, err
	}
	if !similarityInMemoryFits(len(corpus.ids), policy) {
		return nil, "file_backed", receipt, nil
	}
	raw := similarityNarrowRaw(saved.raw, policy)
	if saved.header.Digest == view.Generation().Digest {
		return similarityBuiltFromRaw(corpus, raw, policy), "saved_exact", receipt, nil
	}
	var changed []int64
	for i, id := range corpus.ids {
		if i%1024 == 0 {
			if err := memoryContext(ctx); err != nil {
				return nil, "cancelled", receipt, err
			}
		}
		if fp, ok := saved.fingerprints[id]; !ok || fp != similarityVectorFingerprint(corpus.vectors[i]) {
			changed = append(changed, id)
		}
	}
	for _, id := range saved.ids {
		if _, ok := corpus.index[id]; !ok {
			changed = append(changed, id)
		}
	}
	if len(changed) == 0 {
		return similarityBuiltFromRaw(corpus, raw, policy), "saved_unchanged", receipt, nil
	}
	slices.Sort(changed)
	prior := similarityBuiltFromRaw(&similarityCorpus{ids: saved.ids}, raw, policy)
	built, receipt, err := similarityApplyDelta(ctx, prior, len(saved.ids), corpus, changed, policy)
	if err != nil {
		return nil, "catch_up_failed", receipt, err
	}
	if receipt.fallback != "" {
		return nil, "bulk_change_since_saved", receipt, nil
	}
	return built, "saved_caught_up", receipt, nil
}
