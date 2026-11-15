package jobs

import (
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type rebuildClaimKey struct {
	authority string
	job       seam.OpaqueID
}

var rebuildClaims = struct {
	sync.Mutex
	active map[rebuildClaimKey]bool
}{active: make(map[rebuildClaimKey]bool)}

// claimRebuild prevents a reentrant or peer observer from publishing the same
// job concurrently. A failed owner releases its claim for a later scan.
func (s *Store) claimRebuild(id seam.OpaqueID) func() {
	key := rebuildClaimKey{s.jobs.AuthorityID(), id}
	if key.authority == "" {
		return nil
	}
	rebuildClaims.Lock()
	if rebuildClaims.active[key] {
		rebuildClaims.Unlock()
		return nil
	}
	rebuildClaims.active[key] = true
	rebuildClaims.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() { rebuildClaims.Lock(); delete(rebuildClaims.active, key); rebuildClaims.Unlock() })
	}
}
