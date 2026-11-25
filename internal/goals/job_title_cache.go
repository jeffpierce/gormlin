package goals

import (
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxCachedJobTitles bounds the title cache; past it the cache starts over
// (the next reads open those files again, once).
const maxCachedJobTitles = 4096

// jobTitles keeps the title of each command job a goal view has named. A
// command job's title is made from its command when the job is created and is
// the same in every later write of its file (internal/jobs commandTitle), so
// it is read from the file once per process. Before this every goal read
// opened the file of each of a goal's newest 20 child jobs under the jobs-home
// lock: a Goals or Board refresh of 6 goals held its bridge lane ~1 s on
// 0.1.620, once a second while work ran (gormlin_bugs:270). Only a title read
// from a command job's file is kept: a missing or unreadable file is read
// again next time.
type jobTitles struct {
	mu   sync.Mutex
	byID map[seam.OpaqueID]string
}

func (t *jobTitles) get(id seam.OpaqueID) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	title, ok := t.byID[id]
	return title, ok
}

func (t *jobTitles) put(id seam.OpaqueID, title string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.byID == nil || len(t.byID) >= maxCachedJobTitles {
		t.byID = make(map[seam.OpaqueID]string)
	}
	t.byID[id] = title
}
