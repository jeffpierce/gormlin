package dag

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// peerStoresFixture is two Stores over one jobs root: the peer is a distinct Homes instance that shares the
// plain-file homes and has its own Jobs wrapper and lifecycle gate.
func peerStoresFixture(t *testing.T) (*Store, *Store) {
	t.Helper()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := jobfiles.Open(h.Files, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	other := &homes.Homes{Files: h.Files, Settings: h.Settings, Jobs: peer, Usage: h.Usage}
	return &Store{homes: h}, &Store{homes: other}
}
