package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenHoldOfOperation returns the open hold the given operation is waiting
// on, if it has one. A worker waits on at most one hold at a time; when more
// than one open record names the operation the newest is returned.
func (s *Store) OpenHoldOfOperation(_ context.Context, operation seam.OpaqueID) (seam.DAGHoldSnapshot, bool, error) {
	var out seam.DAGHoldSnapshot
	found := false
	if operation == "" {
		return out, false, nil
	}
	err := s.readAll(func(all []*runDoc) error {
		for _, r := range all {
			for _, h := range r.Holds {
				if h.State != holdOpen || seam.OpaqueID(h.Operation) != operation {
					continue
				}
				if snap := s.holdSnapshot(r, h); !found || snap.Sequence > out.Sequence {
					out, found = snap, true
				}
			}
		}
		return nil
	})
	return out, found && err == nil, err
}
