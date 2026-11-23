package joboutput

import (
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// quotaOwner is shared by captures using one live Jobs authority. References
// last until final coverage has been retained, including uncertain outcomes.
type quotaOwner struct {
	mu            sync.Mutex
	refs          int   // protected by outputQuotas
	seeded        bool  // the background reading of retained jobs has landed
	reading       bool  // a reading is in flight; one reader per authority
	earlyLogged   bool  // the open-before-reading line is logged once per boot
	bytes, chunks int64 // reserved so far: this process's captures, plus the reading once it lands
	// mine holds jobs this process opened a capture for while the reading ran.
	// Their reservations are already in bytes/chunks, so the reading must not
	// add what it finds of them again. It is dropped when the reading lands.
	mine map[seam.OpaqueID]struct{}
}

var outputQuotas = struct {
	sync.Mutex
	owners map[string]*quotaOwner
}{owners: make(map[string]*quotaOwner)}

func retainOutputQuota(authority string) (*quotaOwner, func(), error) {
	if authority == "" {
		return nil, nil, outputErr(seam.CodeJobInvalid, "job output authority is unavailable")
	}
	outputQuotas.Lock()
	q := outputQuotas.owners[authority]
	if q == nil {
		q = &quotaOwner{}
		outputQuotas.owners[authority] = q
	}
	q.refs++
	outputQuotas.Unlock()
	var once sync.Once
	return q, func() {
		once.Do(func() {
			outputQuotas.Lock()
			q.refs--
			if q.refs == 0 {
				delete(outputQuotas.owners, authority)
			}
			outputQuotas.Unlock()
		})
	}, nil
}

// beginReading claims the single reading of retained jobs. It is false, with
// the reason, when a reading is in flight or has landed.
func (q *quotaOwner) beginReading() (ok bool, why string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	switch {
	case q.seeded:
		return false, "already_established"
	case q.reading:
		return false, "already_reading"
	}
	q.reading = true
	return true, ""
}

func (q *quotaOwner) endReading() {
	q.mu.Lock()
	q.reading = false
	q.mu.Unlock()
}

// noteOpen records that this process opened a capture for job. It reports
// true once per owner when the capture opened before the reading landed.
func (q *quotaOwner) noteOpen(job seam.OpaqueID) (early bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.seeded {
		return false
	}
	if q.mine == nil {
		q.mine = make(map[seam.OpaqueID]struct{})
	}
	q.mine[job] = struct{}{}
	early = !q.earlyLogged
	q.earlyLogged = true
	return early
}

func (q *quotaOwner) isMine(job seam.OpaqueID) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, ok := q.mine[job]
	return ok
}

// land adds what the reading found of jobs this process did not open to the
// total so far, and returns the totals. Captures never wait for it.
func (q *quotaOwner) land(found map[string]seedJob) (bytes, chunks int64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for id, job := range found {
		if _, mine := q.mine[seam.OpaqueID(id)]; mine {
			continue
		}
		q.bytes += job.bytes
		q.chunks += job.chunks
	}
	q.seeded, q.mine = true, nil
	return q.bytes, q.chunks
}

// reserve never waits for the reading of retained jobs: it spends against the
// total so far. The bound is enforced against that total, and against the
// whole once the reading lands.
func (q *quotaOwner) reserve(bytes int64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.bytes > seam.JobOutputTotalBytes-bytes || q.chunks >= seam.JobOutputTotalChunks {
		return false
	}
	q.bytes += bytes
	q.chunks++
	return true
}
