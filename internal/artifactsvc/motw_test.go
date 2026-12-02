package artifactsvc

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/artifact"
)

type noopLauncher struct{ opened []string }

func (l *noopLauncher) Open(p string) error   { l.opened = append(l.opened, p); return nil }
func (l *noopLauncher) Reveal(p string) error { l.opened = append(l.opened, p); return nil }

// motwService is a Service over a temp store holding one stored document.
func motwService(t *testing.T) (*Service, *sink, string, *noopLauncher) {
	t.Helper()
	root := t.TempDir()
	store := &artifact.Store{Root: filepath.Join(root, "records"), Objects: objects.Store{Root: filepath.Join(root, "objects")}}
	id := "00000000000000000000000000000001"
	if _, err := store.CreateBytes(context.Background(), id, "Report", "document",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document", "report.docx", "", []byte("PK\x03\x04 fake docx"), "conv", "agent", "op"); err != nil {
		t.Fatal(err)
	}
	logs := &sink{}
	l := &noopLauncher{}
	return New(store, filepath.Join(root, "artifact-open"), l, slog.New(logs)), logs, id, l
}

// The handoff must mark the copy before launching it, and its receipt line
// must say what happened to the mark.
func TestOpenExternalMarksTheCopyAndReceiptsIt(t *testing.T) {
	s, logs, id, l := motwService(t)
	var marked []string
	old := writeZone
	writeZone = func(p string) error { marked = append(marked, p); return nil }
	t.Cleanup(func() { writeZone = old })
	r := s.OpenExternal(context.Background(), seam.ArtifactsOpenCommand{ID: id})
	if !r.OK || len(marked) != 1 || marked[0] != r.Path || len(l.opened) != 1 {
		t.Fatalf("reply %+v marked %v opened %v", r, marked, l.opened)
	}
	if n := logs.countAttr(slog.LevelInfo, "artifact open_external", "motw", "written"); n != 1 {
		t.Fatalf("receipt line with motw=written: %d", n)
	}
	rv := s.Reveal(context.Background(), seam.ArtifactsOpenCommand{ID: id})
	if !rv.OK || len(marked) != 2 {
		t.Fatalf("reveal must mark the same copy too: %+v %v", rv, marked)
	}
}

// A failing stream write does not stop the open and is never quiet: every
// failure is an ERROR (each open is its own operator action), with the count of
// consecutive failures, and the first success afterwards is one INFO recovery.
func TestMotwEveryFailedWriteIsAnErrorAndSuccessRecovers(t *testing.T) {
	s, logs, id, l := motwService(t)
	old := writeZone
	writeZone = func(string) error { return errors.New("volume has no alternate streams") }
	t.Cleanup(func() { writeZone = old })
	for i := 1; i <= 2; i++ {
		if r := s.OpenExternal(context.Background(), seam.ArtifactsOpenCommand{ID: id}); !r.OK {
			t.Fatalf("open %d refused: %+v", i, r)
		}
		if got := logs.count(slog.LevelError, "artifact mark-of-the-web write failed"); got != i {
			t.Fatalf("after failure %d: %d ERROR lines, want %d", i, got, i)
		}
		if n := logs.countAttr(slog.LevelError, "artifact mark-of-the-web write failed", "consecutive_failures", int64(i)); n != 1 {
			t.Fatalf("failure %d: ERROR lines with consecutive_failures=%d: %d, want 1", i, i, n)
		}
	}
	if n := logs.countAttr(slog.LevelError, "artifact mark-of-the-web write failed", "effect", "opened without protected view"); n != 2 {
		t.Fatalf("ERROR lines carrying the effect: %d", n)
	}
	for _, lv := range []slog.Level{slog.LevelDebug, slog.LevelWarn} {
		if n := logs.count(lv, "artifact mark-of-the-web write failed") + logs.count(lv, "artifact mark-of-the-web write keeps failing"); n != 0 {
			t.Fatalf("a failed write must not log at level %v (%d lines)", lv, n)
		}
	}
	if n := logs.countAttr(slog.LevelInfo, "artifact open_external", "motw", "failed"); n != 2 || len(l.opened) != 2 {
		t.Fatalf("receipts with motw=failed: %d, launches %d", n, len(l.opened))
	}
	writeZone = func(string) error { return nil }
	s.OpenExternal(context.Background(), seam.ArtifactsOpenCommand{ID: id})
	if n := logs.countAttr(slog.LevelInfo, "artifact mark-of-the-web write recovered", "failed_before", int64(2)); n != 1 {
		t.Fatalf("recovery lines with failed_before=2: %d", n)
	}
}
func (s *sink) countAttr(level slog.Level, msg, key string, want any) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.recs {
		if r.level == level && r.msg == msg && r.attrs[key] == want {
			n++
		}
	}
	return n
}
