package joboutput

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// quotaOwner is shared by captures using one live Jobs authority. References
// last until final coverage has been retained, including uncertain outcomes.
type quotaOwner struct {
	mu            sync.Mutex
	refs          int // protected by outputQuotas
	seeded        bool
	seeding       chan struct{}
	bytes, chunks int64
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

// seed has a single in-flight reader per authority, but never keeps a quota
// mutex over storage I/O. Waiters can cancel without cancelling that reader.
func (q *quotaOwner) seed(ctx context.Context, read func() (int64, int64, error)) error {
	for {
		q.mu.Lock()
		if q.seeded {
			q.mu.Unlock()
			return nil
		}
		if wait := q.seeding; wait != nil {
			q.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		q.seeding = make(chan struct{})
		wait := q.seeding
		q.mu.Unlock()
		return q.readSeed(read, wait)
	}
}

func (q *quotaOwner) readSeed(read func() (int64, int64, error), wait chan struct{}) (err error) {
	defer func() {
		q.mu.Lock()
		q.seeding = nil
		close(wait)
		q.mu.Unlock()
	}()
	bytes, chunks, err := read()
	if err == nil {
		q.mu.Lock()
		q.bytes, q.chunks, q.seeded = bytes, chunks, true
		q.mu.Unlock()
	}
	return err
}

func (q *quotaOwner) reserve(bytes int64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.seeded || q.bytes > seam.JobOutputTotalBytes-bytes || q.chunks >= seam.JobOutputTotalChunks {
		return false
	}
	q.bytes += bytes
	q.chunks++
	return true
}
