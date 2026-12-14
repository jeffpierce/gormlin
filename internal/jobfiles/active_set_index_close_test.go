package jobfiles

import (
	"sync"
	"testing"
	"time"
)

// Close must wait for the full index build this store started rather than report
// it as a caller's operation. The build adopts the index into the active set, so
// a caller that closed while it was still reading got ErrStoreBusy on the
// platforms where the build was slow enough to overlap the close.
func TestCloseWaitsForItsOwnBackgroundIndexBuild(t *testing.T) {
	s, _, logs := activeSetStore(t, nil)
	if err := s.Write(Job{ID: "build-me", Kind: TrackedChildKind, State: StateRunning}); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	var held, letGo sync.Once
	s.indexReadHook = func() {
		held.Do(func() { close(entered) })
		<-release
	}
	// The hook must never hold a build past the test.
	t.Cleanup(func() { letGo.Do(func() { close(release) }) })
	built := s.BuildIndexInBackground("boot_background")
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the background index build never reached the folder read")
	}
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	select {
	case err := <-closed:
		t.Fatalf("close finished while the store's own index build was still running: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	letGo.Do(func() { close(release) })
	if err := <-built; err != nil {
		t.Fatalf("background index build: %v", err)
	}
	if err := <-closed; err != nil {
		t.Fatalf("close after the build finished: %v", err)
	}
	if logs.count("jobs close joined the background index build") != 1 {
		t.Fatalf("close did not record that it joined the build: %s", logs.String())
	}
}
