package jobfiles

import (
	"os"
	"time"
)

// What ReadRetainedKind read from an archived file is remembered on the root authority, so the second job store
// that reads the archive at boot (the DAG run-artifact store has its own jobs.Store over the same root) finds it
// in memory instead of opening the same thousands of files again. A remembered result carries the file's size and
// modification time and is handed out only while the file still has them; every write, move or delete of the id
// through this root drops it (forgetScannedLocked). The cache is bounded (kindReadCacheBytes of bodies); a result
// that does not fit is simply not remembered and the next reader reads the file.

const kindReadCacheBytes = 48 << 20

type envelopeIdentity struct {
	size    int64
	modTime time.Time
	known   bool
}

type keptKind struct {
	kind     string
	identity envelopeIdentity
	job      Job
	hasBody  bool
}

// envelopeIdentity is the size and modification time of folder/id.json now; known is false when it cannot be read.
func (s *Store) envelopeIdentity(folder, id string) (envelopeIdentity, error) {
	abs, err := s.files.Path(folder + "/" + id + ".json")
	if err != nil {
		return envelopeIdentity{}, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return envelopeIdentity{}, err
	}
	return envelopeIdentity{size: info.Size(), modTime: info.ModTime(), known: true}, nil
}

// keptKindRead is the remembered result for an archived id when the file is unchanged.
func (s *Store) keptKindRead(id, kind string) (keptKind, bool) {
	s.mu.Lock()
	kept, ok := s.kindReads[id]
	s.mu.Unlock()
	if !ok || kept.kind != kind {
		return keptKind{}, false
	}
	now, err := s.envelopeIdentity(ArchiveFolder, id)
	if err != nil || !now.known || now.size != kept.identity.size || !now.modTime.Equal(kept.identity.modTime) {
		s.mu.Lock()
		s.forgetKindReadLocked(id)
		s.mu.Unlock()
		return keptKind{}, false
	}
	kept.job = cloneJob(kept.job)
	return kept, true
}

func (root *rootAuthority) keepKindReadLocked(id, kind string, identity envelopeIdentity, job Job, hasBody bool) {
	size := int64(len(job.Body))
	if prior, ok := root.kindReads[id]; ok {
		root.kindReadBytes -= int64(len(prior.job.Body))
		delete(root.kindReads, id)
	}
	if root.kindReadBytes+size > kindReadCacheBytes {
		return
	}
	if root.kindReads == nil {
		root.kindReads = make(map[string]keptKind)
	}
	root.kindReads[id] = keptKind{kind: kind, identity: identity, job: cloneJob(job), hasBody: hasBody}
	root.kindReadBytes += size
}

func (root *rootAuthority) forgetKindReadLocked(id string) {
	if prior, ok := root.kindReads[id]; ok {
		root.kindReadBytes -= int64(len(prior.job.Body))
		delete(root.kindReads, id)
	}
}
