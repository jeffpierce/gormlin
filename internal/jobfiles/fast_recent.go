package jobfiles

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

type recentStats struct {
	listed, opened int
	complete       bool
}

type recentCandidate struct {
	id  string
	mod time.Time
}

// recentOfKind reads the newest files of the active folder that hold jobs of kind not already in have, until the
// newest `want` jobs of the kind (have included) are all known. The jobs of have are the unfinished ones the
// saved set named; their created_at times seed the cutoff. A file is read by its envelope header first (the first
// few KB), so a child or goal file of any size costs one small read. complete is false when it stopped with files
// unread. It fails (and the caller uses the index) when the folder cannot be listed or the open limit is reached.
func (s *Store) recentOfKind(kind string, want int, have []Job) ([]Job, recentStats, error) {
	var stats recentStats
	folder := KindFolder(kind)
	dir, err := s.files.Path(folder)
	if err != nil {
		return nil, stats, err
	}
	entries, err := os.ReadDir(dir)
	if IsMissing(err) {
		return nil, recentStats{complete: true}, nil
	}
	if err != nil {
		return nil, stats, fmt.Errorf("list %s: %w", folder, err)
	}
	known := make(map[string]struct{}, len(have))
	created := make([]time.Time, 0, len(have)+want)
	for _, job := range have {
		known[job.ID] = struct{}{}
		created = append(created, job.CreatedAt)
	}
	cands := make([]recentCandidate, 0, len(entries))
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !validID.MatchString(id) || entry.IsDir() {
			continue
		}
		stats.listed++
		if _, done := known[id]; done {
			continue
		}
		mod := time.Now() // a file whose time cannot be read is read first
		if info, infoErr := entry.Info(); infoErr == nil {
			mod = info.ModTime()
		}
		cands = append(cands, recentCandidate{id: id, mod: mod})
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].mod.After(cands[j].mod) })
	sortDesc := func() { sort.Slice(created, func(i, j int) bool { return created[i].After(created[j]) }) }
	sortDesc()
	var found []Job
	stats.complete = true
	for _, cand := range cands {
		// An unread file was last written at cand.mod or earlier and was created no later than that, so once the
		// wanted jobs are in hand and the last of them is newer than this file, nothing unread can displace them.
		if len(created) >= want && cand.mod.Add(fastCutoffMargin).Before(created[want-1]) {
			stats.complete = false
			break
		}
		if stats.opened >= fastRecentOpenCap {
			return nil, stats, errFastTooDeep
		}
		stats.opened++
		job, match, err := s.readKindFile(cand.id, kind)
		switch {
		case err != nil:
			s.log.Error("job file unreadable", "module", "jobs", "file", folder+"/"+cand.id+".json", "error", err.Error(),
				"effect", "job skipped; it will not appear in Jobs until the full index reads it")
		case match:
			found = append(found, job)
			created = append(created, job.CreatedAt)
			sortDesc()
		}
	}
	return found, stats, nil
}

// readKindFile reads one active file for a job of kind. match is false for a job of another kind (read only as far
// as its header when the file is large) and for a file that moved away since it was listed.
func (s *Store) readKindFile(id, kind string) (job Job, match bool, err error) {
	raw := s.readRawEnvelope(KindFolder(kind), id, false, kind, false)
	switch {
	case raw.gone, raw.headerOnly:
		return Job{}, false, nil
	case raw.err != nil:
		return Job{}, false, raw.err
	}
	if err := json.Unmarshal(raw.data, &job); err != nil {
		return Job{}, false, fmt.Errorf("decode %s/%s.json: %w", KindFolder(kind), id, err)
	}
	if job.ID != id || job.Kind == "" || job.State == "" {
		return Job{}, false, fmt.Errorf("job %s has an invalid envelope", id)
	}
	return job, job.Kind == kind, nil
}
