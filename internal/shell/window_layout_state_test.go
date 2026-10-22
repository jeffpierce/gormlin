//go:build windows || darwin

package shell

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

func TestWindowLayoutObservationRestoresNormalBoundsAndMaximizedState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profile", "window-layout.json")
	fallback := Bounds{X: 0, Y: 0, Width: 1024, Height: 768}
	initial, restored, err := restoreWindowLayout(path, fallback)
	if err != nil || restored || initial.Width != 1024 {
		t.Fatalf("fresh profile layout = %+v, restored=%t, err=%v", initial, restored, err)
	}
	writer := newWindowLayoutWriter(path, initial)
	if err := writer.observe(cef.WindowBounds{X: -320, Y: 64, W: 1440, H: 900}); err != nil {
		t.Fatal(err)
	}
	if err := writer.observe(cef.WindowBounds{X: 0, Y: 0, W: 1920, H: 1080, Maximized: true}); err != nil {
		t.Fatal(err)
	}
	got, restored, err := restoreWindowLayout(path, fallback)
	if err != nil || !restored {
		t.Fatalf("saved layout was not restored: restored=%t, err=%v", restored, err)
	}
	if got.X != -320 || got.Y != 64 || got.Width != 1440 || got.Height != 900 || !got.Maximized {
		t.Fatalf("restored layout = %+v", got)
	}
	if err := writer.observe(cef.WindowBounds{X: -300, Y: 100, W: 1280, H: 800}); err != nil {
		t.Fatal(err)
	}
	got, restored, err = restoreWindowLayout(path, fallback)
	if err != nil || !restored || got.Maximized || got.X != -300 || got.Width != 1280 || got.Height != 800 {
		t.Fatalf("normal restore did not replace saved bounds: %+v, restored=%t, err=%v", got, restored, err)
	}
}

func TestWindowLayoutCloseFlushPersistsLastQueuedBounds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "window-layout.json")
	fallback := Bounds{Width: 1024, Height: 768}
	initial, _, err := restoreWindowLayout(path, fallback)
	if err != nil {
		t.Fatal(err)
	}
	writer := newWindowLayoutWriter(path, initial)
	queued := make(chan cef.WindowBounds, 1)
	queued <- cef.WindowBounds{X: 20, Y: 30, W: 1280, H: 820}
	persistPendingWindowBounds(queued, writer.observe, slog.New(slog.NewTextHandler(io.Discard, nil)))
	got, restored, err := restoreWindowLayout(path, fallback)
	if err != nil || !restored || got.X != 20 || got.Y != 30 || got.Width != 1280 || got.Height != 820 {
		t.Fatalf("close flush missed last bounds: %+v, restored=%t, err=%v", got, restored, err)
	}
}

func TestWindowLayoutMinimizeAndMaximizePreserveLastNormalRect(t *testing.T) {
	path := filepath.Join(t.TempDir(), "window-layout.json")
	fallback := Bounds{X: 10, Y: 20, Width: 1000, Height: 700}
	initial, _, err := restoreWindowLayout(path, fallback)
	if err != nil {
		t.Fatal(err)
	}
	writer := newWindowLayoutWriter(path, initial)
	if err := writer.observe(cef.WindowBounds{X: 80, Y: 90, W: 1400, H: 900}); err != nil {
		t.Fatal(err)
	}
	if err := writer.observe(cef.WindowBounds{X: -32000, Y: -32000, W: 0, H: 0, Minimized: true}); err != nil {
		t.Fatal(err)
	}
	if err := writer.observe(cef.WindowBounds{X: 0, Y: 0, W: 1920, H: 1080, Maximized: true}); err != nil {
		t.Fatal(err)
	}
	if err := writer.observe(cef.WindowBounds{X: -32000, Y: -32000, W: 0, H: 0, Minimized: true}); err != nil {
		t.Fatal(err)
	}
	got, restored, err := restoreWindowLayout(path, fallback)
	if err != nil || !restored || !got.Maximized || got.X != 80 || got.Y != 90 || got.Width != 1400 || got.Height != 900 {
		t.Fatalf("minimize/maximize replaced the normal rectangle: %+v, restored=%t, err=%v", got, restored, err)
	}
}

func TestWindowLayoutObserverJoinWaitsForPendingCloseFlush(t *testing.T) {
	path := filepath.Join(t.TempDir(), "window-layout.json")
	fallback := Bounds{Width: 1024, Height: 768}
	initial, _, err := restoreWindowLayout(path, fallback)
	if err != nil {
		t.Fatal(err)
	}
	writer := newWindowLayoutWriter(path, initial)
	bounds := make(chan cef.WindowBounds, 1)
	closed := make(chan struct{})
	entered, release := make(chan struct{}), make(chan struct{})
	observe := func(value cef.WindowBounds) error {
		select {
		case <-entered:
		default:
			close(entered)
			<-release
		}
		return writer.observe(value)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	done := observeWindowLayoutEvents(bounds, closed, observe, log)
	bounds <- cef.WindowBounds{X: 10, Y: 20, W: 1100, H: 700}
	<-entered
	bounds <- cef.WindowBounds{X: 40, Y: 50, W: 1320, H: 860}
	close(closed)
	select {
	case <-done:
		t.Fatal("layout observer reported completion while its writer was blocked")
	default:
	}
	close(release)
	<-done
	got, restored, err := restoreWindowLayout(path, fallback)
	if err != nil || !restored || got.X != 40 || got.Y != 50 || got.Width != 1320 || got.Height != 860 {
		t.Fatalf("joined close did not flush queued final bounds: %+v, restored=%t, err=%v", got, restored, err)
	}
}
