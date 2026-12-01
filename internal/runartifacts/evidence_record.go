package runartifacts

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A finished run's exported evidence is recorded on disk, one file per run under run-artifacts/evidence/, so the
// next start neither exports it again nor loses it from the Board. Before this record existed the exports were
// in-process only (memory.go), so every start re-read every finished run's command jobs and copied every one of its
// transcripts again: 112 runs and 103.6 s at the 2026-11-24 boot on a copy of Jeff's data, 181 runs and 151.1 s on
// his live boot, 34% of the boot's CPU (gormlin_bugs:270).
//
// The record holds what was exported (each export's digest, size and readable name), the run's revision when the
// export began and its state. A run counts as changed after export when its revision differs: every write of the
// run's record moves it (dag runDoc.touch), and the exported evidence is built from that record (its parent, tasks,
// attempts and their accepted invocations, dag/artifact_transcripts.go) and from the command jobs started under it,
// which all end before the run does. The parent conversation going on after the run ended is not a change of the
// run: its coordinate stays fixed after the run ended.
const (
	evidenceRecordSchema       = "gormlin.run_artifacts.evidence-record.v2"
	legacyEvidenceRecordSchema = "gormlin.run_artifacts.evidence-record.v1"
)

type evidenceRecord struct {
	Schema      string         `json:"schema"`
	RunID       seam.OpaqueID  `json:"run_id"`
	RunRevision int64          `json:"run_revision"`
	RunState    string         `json:"run_state"`
	RecordedAt  time.Time      `json:"recorded_at"`
	Exports     []exportRecord `json:"exports"`
}

// evidenceRecords is what this process knows of the records on disk: each recorded run's revision.
type evidenceRecords struct {
	once      sync.Once
	mu        sync.Mutex
	revisions map[seam.OpaqueID]int64
}

func (s *Store) evidenceDir() string {
	if s.objects.Root == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(s.objects.Root), "run-artifacts", "evidence")
}

// recordedRevision is the revision a run's evidence was recorded at, if it was.
func (s *Store) recordedRevision(run seam.OpaqueID) (int64, bool) {
	s.loadEvidenceRecords()
	s.records.mu.Lock()
	defer s.records.mu.Unlock()
	revision, ok := s.records.revisions[run]
	return revision, ok
}

// loadEvidenceRecords reads every run's record once per process and puts its exports where the Board's catalog,
// Open and the prune pass find them (memory.go). A record that cannot be read is logged with its cause and left
// out: that run is exported again by the next sweep, and its record rewritten.
func (s *Store) loadEvidenceRecords() {
	s.records.once.Do(func() {
		s.records.mu.Lock()
		s.records.revisions = map[seam.OpaqueID]int64{}
		s.records.mu.Unlock()
		dir := s.evidenceDir()
		if dir == "" {
			return
		}
		began := time.Now()
		entries, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			s.log.Warn("run evidence records not read", "dir", dir, "cause", err.Error(), "effect", "every finished run's evidence is exported again by the catch-up sweep")
			return
		}
		var runs, exports, unreadable int
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			rec, readErr := readEvidenceRecord(path)
			if readErr != nil {
				unreadable++
				s.log.Warn("run evidence record unreadable", "path", path, "cause", readErr.Error(), "effect", "that run's evidence is exported again and its record rewritten")
				continue
			}
			exports += s.mem.restore(rec.Exports)
			if rec.Schema == evidenceRecordSchema {
				s.records.mu.Lock()
				s.records.revisions[rec.RunID] = rec.RunRevision
				s.records.mu.Unlock()
				s.restoreTranscriptStatus(rec.RunID)
			}
			// v1 may have omitted oversized sources. Restore its copies
			// immediately; one metadata-only refresh fills in the omissions.
			runs++
		}
		s.log.Info("run evidence records loaded", "receipt", true, "dir", dir, "runs", runs, "exports", exports, "unreadable", unreadable,
			"elapsed_ms", time.Since(began).Milliseconds())
	})
}

func readEvidenceRecord(path string) (evidenceRecord, error) {
	var rec evidenceRecord
	raw, err := os.ReadFile(path)
	if err != nil {
		return rec, err
	}
	if err = json.Unmarshal(raw, &rec); err != nil {
		return rec, err
	}
	if (rec.Schema != evidenceRecordSchema && rec.Schema != legacyEvidenceRecordSchema) || rec.RunID == "" {
		return rec, errors.New("not a run evidence record of schema " + evidenceRecordSchema)
	}
	for _, e := range rec.Exports {
		if e.Run != rec.RunID || (!e.Referenced && e.Digest == "") ||
			(e.Referenced && (rec.Schema != evidenceRecordSchema || !e.Settled || e.Digest != "" || e.Resource == "" || (e.Kind != "transcript" && (e.Kind != "job_output" || e.Attempt == "")))) {
			return rec, errors.New("an export in the record is not retained evidence of this run")
		}
	}
	return rec, nil
}

// saveEvidenceRecord writes the run's record: every export this process holds for the run, at the revision its
// refresh began with. It replaces the file whole (temporary file, then rename), so a reader never sees half of one.
func (s *Store) saveEvidenceRecord(ctx context.Context, info RunInfo, run seam.OpaqueID) error {
	dir := s.evidenceDir()
	if dir == "" {
		return errors.New("run artifacts: no object store root, so no evidence record")
	}
	exports := s.mem.runExports(run)
	body, err := json.Marshal(evidenceRecord{Schema: evidenceRecordSchema, RunID: run, RunRevision: info.Revision, RunState: info.State,
		RecordedAt: time.Now().UTC(), Exports: exports})
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".record-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err = tmp.Write(body); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmpName, filepath.Join(dir, safeComponent(string(run))+".json"))
	}
	if err != nil {
		return err
	}
	s.records.mu.Lock()
	s.records.revisions[run] = info.Revision
	s.records.mu.Unlock()
	s.log.DebugContext(ctx, "run evidence recorded", "run_id", run, "run_revision", info.Revision, "run_state", info.State, "exports", len(exports), "bytes", len(body))
	return nil
}

// restore adds recorded exports this process does not hold yet (by source id) and reports how many it added.
func (m *memory) restore(recs []exportRecord) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	have := make(map[seam.OpaqueID]bool, len(m.exports))
	for _, r := range m.exports {
		have[r.Source] = true
	}
	added := 0
	for i := range recs {
		if !have[recs[i].Source] {
			rec := recs[i]
			m.exports = append(m.exports, &rec)
			added++
		}
	}
	return added
}

// runExports is the retained copies and settled references of a finished run.
func (m *memory) runExports(run seam.OpaqueID) []exportRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []exportRecord{}
	for _, r := range m.exports {
		if r.Run == run && (!r.Referenced || r.Settled) {
			out = append(out, *r)
		}
	}
	return out
}
