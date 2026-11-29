package joboutput

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type piece struct {
	source seam.JobOutputSource
	data   []byte
}

// writeClosed leaves pieces as a finished capture does: one log line each and
// the closed coverage in the job file.
func (r *captureRig) writeClosed(pieces []piece) seam.JobTarget {
	r.t.Helper()
	target := r.admit()
	var at int64
	for _, p := range pieces {
		line := logLine{Start: at, End: at + int64(len(p.data)), Source: p.source, Data: p.data}
		if err := r.h.Files.AppendJSONL(logPath(target), line); err != nil {
			r.t.Fatal(err)
		}
		at = line.End
	}
	cov := seam.JobOutputCoverage{JobTarget: target, DurableThrough: at, RetainedBytes: at,
		ReservedBytes: at + int64(len(pieces))*seam.JobOutputChunkOverheadBytes, ReservedChunks: int64(len(pieces)), Closed: true, DrainComplete: true}
	if err := r.repo.RecordOutput(context.Background(), target, cov); err != nil {
		r.t.Fatal(err)
	}
	return target
}

// pagedStreams reads every page and returns each stream as the pages gave it.
func pagedStreams(t *testing.T, s *Store, target seam.JobTarget) map[seam.JobOutputSource]string {
	t.Helper()
	got := map[seam.JobOutputSource]*strings.Builder{seam.JobStdout: {}, seam.JobStderr: {}}
	var cursor int64
	for {
		page, err := s.Read(context.Background(), seam.JobOutputQuery{JobTarget: target, Cursor: cursor, MaxBytes: seam.JobOutputQueryBytes})
		if err != nil {
			t.Fatal(err)
		}
		for _, part := range page.Parts {
			if part.Gap || part.Start != cursor {
				t.Fatalf("part %d-%d gap=%v at cursor %d in fully retained output", part.Start, part.End, part.Gap, cursor)
			}
			got[part.Source].Write(part.Data)
			cursor = part.End
		}
		if !page.HasMore {
			return map[seam.JobOutputSource]string{seam.JobStdout: got[seam.JobStdout].String(), seam.JobStderr: got[seam.JobStderr].String()}
		}
		if page.NextCursor != cursor {
			t.Fatalf("next cursor %d after parts ending at %d", page.NextCursor, cursor)
		}
	}
}

// Reproduced by the review of 0aa5382c8: stdout and stderr share one offset
// space, so more than a window of stderr can lie between two pieces of one
// stdout credential. Each stream must still come back exactly as it does when
// the whole stream is masked in one piece, in both directions: the value after
// its label, and the rest of a key after its first bytes.
func TestPagedStreamsMaskLikeTheWholeStreamAcrossTheOtherStream(t *testing.T) {
	windowedRedaction(t)
	noise := bytes.Repeat([]byte("e"), seam.JobOutputChunkBytes)
	filler := bytes.Repeat([]byte("plain stdout text 0123456789\n"), 4000) // 116 KB, so pages end inside stdout too
	pieces := []piece{{seam.JobStdout, []byte("Authorization: Bearer ")}}
	for i := 0; i < 9; i++ { // 288 KiB of stderr, more than the context window
		pieces = append(pieces, piece{seam.JobStderr, noise})
	}
	pieces = append(pieces, piece{seam.JobStdout, []byte("abcdefghijklmnopqrstuvwxyz\n")})
	pieces = append(pieces, piece{seam.JobStdout, filler})
	pieces = append(pieces, piece{seam.JobStdout, []byte("key sk-proj-abcdefghij")}) // the first bytes of a key
	for i := 0; i < 9; i++ {
		pieces = append(pieces, piece{seam.JobStderr, noise})
	}
	pieces = append(pieces, piece{seam.JobStdout, []byte("klmnopqrstuvwxyz0123456789abcdefgh done\n")})

	whole := map[seam.JobOutputSource]*bytes.Buffer{seam.JobStdout: {}, seam.JobStderr: {}}
	for _, p := range pieces {
		whole[p.source].Write(p.data)
	}
	wantOut, _ := diag.RedactTextPreservingLength(whole[seam.JobStdout].String())
	wantErr, _ := diag.RedactTextPreservingLength(whole[seam.JobStderr].String())
	if strings.Contains(wantOut, "abcdefghijklmnopqrstuvwxyz\n") || strings.Contains(wantOut, "sk-proj-abcdefghij") {
		t.Fatal("the redactor did not mask the planted credentials; this test would prove nothing")
	}

	r := newCaptureRig(t)
	target := r.writeClosed(pieces)
	got := pagedStreams(t, r.out, target)
	if got[seam.JobStdout] != wantOut {
		t.Fatalf("paged stdout differs from stdout masked whole; a credential split by stderr was returned unmasked")
	}
	if got[seam.JobStderr] != wantErr {
		t.Fatalf("paged stderr differs from stderr masked whole")
	}

	// A caller may start anywhere and ask for any size. Start a page at every
	// piece, once just that piece long and once a full page, and hold each
	// returned part against the same bytes of its stream masked whole.
	want := map[seam.JobOutputSource]string{seam.JobStdout: wantOut, seam.JobStderr: wantErr}
	type placed struct{ start, streamStart int64 }
	var where []placed
	var at int64
	streamAt := map[seam.JobOutputSource]int64{}
	for _, p := range pieces {
		where = append(where, placed{at, streamAt[p.source]})
		at += int64(len(p.data))
		streamAt[p.source] += int64(len(p.data))
	}
	for i, p := range pieces {
		for _, size := range []int{min(len(p.data), seam.JobOutputQueryBytes), seam.JobOutputQueryBytes} {
			page, err := r.out.Read(context.Background(), seam.JobOutputQuery{JobTarget: target, Cursor: where[i].start, MaxBytes: size})
			if err != nil {
				t.Fatal(err)
			}
			for _, part := range page.Parts {
				owner := len(where) - 1
				for owner > 0 && where[owner].start > part.Start {
					owner--
				}
				offset := where[owner].streamStart + part.Start - where[owner].start
				if part.Gap || part.Source != pieces[owner].source || string(part.Data) != want[part.Source][offset:offset+int64(len(part.Data))] {
					t.Fatalf("page at cursor %d size %d: part %d-%d of %s is not that stream masked whole (gap=%v)", where[i].start, size, part.Start, part.End, part.Source, part.Gap)
				}
			}
		}
	}
}

// Reproduced by the same review: a closed capture whose log is gone must stay
// an error, not become complete coverage with a not_retained gap.
func TestClosedCaptureWithMissingLogIsAnError(t *testing.T) {
	r := newCaptureRig(t)
	target := r.writeClosed([]piece{{seam.JobStdout, []byte("x")}})
	if _, err := r.out.Read(context.Background(), seam.JobOutputQuery{JobTarget: target}); err != nil {
		t.Fatalf("read with the log present: %v", err) // also remembers the check
	}
	path, err := r.h.Files.Path(logPath(target))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if cov, err := r.out.Inspect(context.Background(), target); err == nil {
		t.Fatalf("inspect passed a closed capture whose log is missing: %+v", cov)
	}
	if page, err := r.out.Read(context.Background(), seam.JobOutputQuery{JobTarget: target}); err == nil {
		t.Fatalf("read passed a closed capture whose log is missing: %+v", page)
	}
}
