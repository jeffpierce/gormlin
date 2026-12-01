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

// A failing stream write does not stop the open, is never silent, and WARNs
// once when it keeps failing (gormlin:284), not on every retry.
func TestMotwFailureIsReportedAndWarnsOnlyWhenItRepeats(t *testing.T) {
	s, logs, id, l := motwService(t)
	old := writeZone
	writeZone = func(string) error { return errors.New("volume has no alternate streams") }
	t.Cleanup(func() { writeZone = old })
	for i := 1; i <= 5; i++ {
		if r := s.OpenExternal(context.Background(), seam.ArtifactsOpenCommand{ID: id}); !r.OK {
			t.Fatalf("open %d refused: %+v", i, r)
		}
		wantWarn := 0
		if i >= motwWarnAfter {
			wantWarn = 1
		}
		if got := logs.count(slog.LevelWarn, "artifact mark-of-the-web write keeps failing"); got != wantWarn {
			t.Fatalf("after failure %d: %d WARNs, want %d", i, got, wantWarn)
		}
	}
	if got := logs.count(slog.LevelDebug, "artifact mark-of-the-web write failed"); got != 4 {
		t.Fatalf("DEBUG lines: %d, want 4", got)
	}
	if n := logs.countAttr(slog.LevelInfo, "artifact open_external", "motw", "failed"); n != 5 || len(l.opened) != 5 {
		t.Fatalf("receipts with motw=failed: %d, launches %d", n, len(l.opened))
	}
	writeZone = func(string) error { return nil }
	s.OpenExternal(context.Background(), seam.ArtifactsOpenCommand{ID: id})
	if got := logs.count(slog.LevelInfo, "artifact mark-of-the-web write recovered"); got != 1 {
		t.Fatalf("recovery lines: %d", got)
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
