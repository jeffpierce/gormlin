//go:build windows

package shell

import (
	"sync"
	"testing"
)

// No native calls: readiness never fires. This exercises cancellation before
// late creation, including repeated stop requests and retained worker ownership.
func TestTrayPendingStartCancellationOwned(t *testing.T) {
	t1 := &tray{stop: make(chan struct{}), done: make(chan struct{}), readyWindow: make(chan struct{})}
	if !activeTray.CompareAndSwap(nil, t1) {
		t.Fatal("unexpected live tray in synthetic fixture")
	}
	defer activeTray.CompareAndSwap(t1, nil)
	var group sync.WaitGroup
	for i := 0; i < 8; i++ {
		group.Add(1)
		go func() { defer group.Done(); t1.requestStop() }()
	}
	group.Wait()
	select {
	case <-t1.stop:
	default:
		t.Fatal("late worker not cancelled")
	}
	if activeTray.Load() != t1 {
		t.Fatal("cancelled worker lost lifecycle ownership before termination")
	}
	select {
	case <-t1.done:
		t.Fatal("cancellation falsely reported worker termination")
	default:
	}
}
