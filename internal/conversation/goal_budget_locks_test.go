package conversation

import (
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Chain order and shard collisions cannot make a reader acquire the same
// lock twice or deadlock another chain using the reverse coordinate order.
func TestGoalAcceptedWorkChainLocks(t *testing.T) {
	first := seam.OpaqueID("lock-first")
	var collision, independent seam.OpaqueID
	for i := 0; collision == "" || independent == ""; i++ {
		candidate := seam.OpaqueID(fmt.Sprintf("lock-%d", i))
		if acceptedWorkShard(candidate) == acceptedWorkShard(first) {
			collision = candidate
		} else if independent == "" {
			independent = candidate
		}
	}
	done := make(chan struct{}, 2)
	for _, pair := range [][2]seam.OpaqueID{{first, independent}, {independent, first}} {
		go func(pair [2]seam.OpaqueID) {
			unlock := lockAcceptedWork(pair[0], pair[1], collision)
			unlock()
			done <- struct{}{}
		}(pair)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("oppositely ordered chains deadlocked")
		}
	}
	// An unrelated shard can enter while a colliding chain is held.
	unlock := lockAcceptedWork(first, collision)
	defer unlock()
	entered := make(chan struct{})
	go func() { release := lockAcceptedWork(independent); release(); close(entered) }()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("unrelated shard was blocked")
	}
}
