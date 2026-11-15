package joboutput

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type outputAppendKey struct {
	authority string
	job       seam.OpaqueID
}

var outputAppendOwners = struct {
	sync.Mutex
	active   map[outputAppendKey]chan struct{}
	captures map[outputAppendKey]struct{}
}{active: make(map[outputAppendKey]chan struct{}), captures: make(map[outputAppendKey]struct{})}

// One live capture owns a job's output across Store wrappers. Its surrounding
// job owner registration keeps the authority and placement stable until final
// coverage is recorded or the process exits.
func beginOutputCapture(authority string, target seam.JobTarget) (func(), error) {
	if authority == "" {
		return nil, outputErr(seam.CodeJobInvalid, "job output authority is unavailable")
	}
	key := outputAppendKey{authority: authority, job: target.JobID}
	outputAppendOwners.Lock()
	if _, exists := outputAppendOwners.captures[key]; exists || len(outputAppendOwners.captures) >= 1024 {
		outputAppendOwners.Unlock()
		return nil, outputErr(seam.CodeJobConflict, "job output capture is already owned or capacity is busy")
	}
	outputAppendOwners.captures[key] = struct{}{}
	outputAppendOwners.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			outputAppendOwners.Lock()
			delete(outputAppendOwners.captures, key)
			outputAppendOwners.Unlock()
		})
	}, nil
}

// One output log has one appender even when multiple Store wrappers refer to
// the same Jobs authority. The registry mutex is never held over file I/O.
func beginOutputAppend(ctx context.Context, authority string, target seam.JobTarget) (func(), error) {
	if authority == "" {
		return nil, outputErr(seam.CodeJobInvalid, "job output authority is unavailable")
	}
	key := outputAppendKey{authority: authority, job: target.JobID}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		outputAppendOwners.Lock()
		wait := outputAppendOwners.active[key]
		if wait == nil {
			if len(outputAppendOwners.active) >= 1024 {
				outputAppendOwners.Unlock()
				return nil, outputErr(seam.CodeJobConflict, "job output append capacity is busy")
			}
			done := make(chan struct{})
			outputAppendOwners.active[key] = done
			outputAppendOwners.Unlock()
			var once sync.Once
			return func() {
				once.Do(func() {
					outputAppendOwners.Lock()
					delete(outputAppendOwners.active, key)
					close(done)
					outputAppendOwners.Unlock()
				})
			}, nil
		}
		outputAppendOwners.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
