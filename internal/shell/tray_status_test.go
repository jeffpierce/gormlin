//go:build windows || darwin

package shell

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// The tray reads the work counts once and then only when they are reported
// changed: nothing is read while work stands still, and a change is shown at once.
func TestTrayStatusReadsOnlyWhenWorkChanges(t *testing.T) {
	var mu sync.Mutex
	reads, working := 0, 0
	var shown []string
	source := TrayStatusSource(func(context.Context) (int, int, error) {
		mu.Lock()
		defer mu.Unlock()
		reads++
		return working, 0, nil
	})
	stop, wake := make(chan struct{}), statewatch.NewSignal()
	done := make(chan struct{})
	go func() {
		defer close(done)
		followTrayStatus(stop, wake.C(), func() TrayStatusSource { return source }, func(text string) {
			mu.Lock()
			shown = append(shown, text)
			mu.Unlock()
		})
	}()
	t.Cleanup(func() { close(stop); <-done })
	state := func() (int, []string) { mu.Lock(); defer mu.Unlock(); return reads, append([]string(nil), shown...) }
	deadline := time.Now().Add(time.Second)
	for n, _ := state(); n < 1; n, _ = state() {
		if time.Now().After(deadline) {
			t.Fatal("the tray never read its source")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	if n, _ := state(); n != 1 {
		t.Fatalf("%d tray reads with nothing changed", n)
	}
	time.Sleep(trayGap)
	mu.Lock()
	working = 2
	mu.Unlock()
	changed := time.Now()
	wake.Raise()
	for _, got := state(); len(got) < 2; _, got = state() {
		if time.Since(changed) > time.Second {
			t.Fatalf("the change was not shown: %v", got)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if lag := time.Since(changed); lag > 200*time.Millisecond {
		t.Fatalf("shown %s after the change", lag)
	}
	if _, got := state(); got[1] != "Gormlin: 2 working" {
		t.Fatalf("tray shows %q", got[1])
	}
}
