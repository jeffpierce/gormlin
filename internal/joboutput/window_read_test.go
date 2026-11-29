package joboutput

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// windowedRedaction makes every output, however small, read through the
// bounded window that output over exactRedactionBytes gets.
func windowedRedaction(t *testing.T) {
	t.Helper()
	saved := exactRedactionBytes
	exactRedactionBytes = -1
	t.Cleanup(func() { exactRedactionBytes = saved })
}

// readAll pages a job's stdout from cursor 0 the way a caller does.
func readAll(t *testing.T, s *Store, target seam.JobTarget) (data []byte, pages int, masked int64) {
	t.Helper()
	var cursor int64
	for {
		page, err := s.Read(context.Background(), seam.JobOutputQuery{JobTarget: target, Cursor: cursor, MaxBytes: seam.JobOutputQueryBytes})
		if err != nil {
			t.Fatal(err)
		}
		pages++
		masked += page.RedactedBytes
		for _, part := range page.Parts {
			if part.Gap {
				t.Fatalf("page %d has a gap %d-%d (%s) in fully retained output", pages, part.Start, part.End, part.GapReason)
			}
			data = append(data, part.Data...)
		}
		if !page.HasMore {
			return data, pages, masked
		}
		if page.NextCursor <= cursor {
			t.Fatalf("cursor did not advance past %d", cursor)
		}
		cursor = page.NextCursor
	}
}

// A page loads only itself and the redaction context around it, and what the
// pages return together is exactly the whole output masked in one piece: a
// credential that straddles a page edge is masked on both sides of it.
func TestPagesReadAWindowAndMaskAcrossPageEdges(t *testing.T) {
	windowedRedaction(t)
	const pageBytes = seam.JobOutputQueryBytes
	secrets := []string{
		"Authorization: Bearer abcdefghijklmnopqrstuvwxyz0123456789ABCD",
		"key sk-proj-abcdefghijklmnopqrstuvwxyz0123456789abcdefgh done",
	}
	whole := bytes.Repeat([]byte("the quick brown fox jumps over the lazy dog 0123456789\n"), 8000) // 440 KB
	// One secret begins a few bytes before the first page edge, the other before the fourth.
	copy(whole[pageBytes-24:], secrets[0])
	copy(whole[4*pageBytes-20:], secrets[1])
	want, _ := diag.RedactTextPreservingLength(string(whole))
	if want == string(whole) || strings.Contains(want, "abcdefghijklmnopqrstuvwxyz0123456789") {
		t.Fatalf("the redactor did not mask the planted secrets; this test would prove nothing")
	}

	// The log and its closed coverage, as a finished capture leaves them.
	r := newCaptureRig(t)
	target := r.admit()
	var chunks int64
	for at := 0; at < len(whole); at += 10_000 { // chunk edges that are not page edges
		end := min(at+10_000, len(whole))
		if err := r.h.Files.AppendJSONL(logPath(target), logLine{Start: int64(at), End: int64(end), Source: seam.JobStdout, Data: whole[at:end]}); err != nil {
			t.Fatal(err)
		}
		chunks++
	}
	cov := seam.JobOutputCoverage{JobTarget: target, DurableThrough: int64(len(whole)), RetainedBytes: int64(len(whole)),
		ReservedBytes: int64(len(whole)) + chunks*seam.JobOutputChunkOverheadBytes, ReservedChunks: chunks, Closed: true, DrainComplete: true}
	if err := r.repo.RecordOutput(context.Background(), target, cov); err != nil {
		t.Fatal(err)
	}

	got, pages, masked := readAll(t, r.out, target)
	if string(got) != want {
		t.Fatalf("paged output differs from the whole output masked at once (%d pages, %d vs %d bytes)", pages, len(got), len(want))
	}
	if pages < len(whole)/pageBytes || masked == 0 {
		t.Fatalf("pages=%d masked=%d: expected a multi-page read with masked bytes", pages, masked)
	}

	// A page deep in the output holds only its window, not what came before.
	deep := int64(5 * pageBytes)
	projected, err := r.out.projectedSegments(context.Background(), target, pageWindow{cursor: deep, through: deep + pageBytes,
		durable: cov.DurableThrough, context: redactionContextBytes, finished: true, required: true})
	if err != nil {
		t.Fatal(err)
	}
	var held int64
	for _, segment := range projected.segments {
		held += int64(len(segment.data))
	}
	if limit := int64(pageBytes + 2*redactionContextBytes + 2*seam.JobOutputChunkBytes); held > limit || held == 0 {
		t.Fatalf("a page held %d bytes of a %d byte output; the window allows %d", held, len(whole), limit)
	}
}

// A job that writes in many small pieces keeps all of it. A count of 4096
// chunks once ended retention here with a few KiB kept (ruling gormlin:274).
func TestManySmallChunksAreAllRetained(t *testing.T) {
	r := newCaptureRig(t)
	target := r.admit()
	c, err := r.out.Open(context.Background(), target, r.owner)
	if err != nil {
		t.Fatal(err)
	}
	const writes = 4200
	for i := 0; i < writes; i++ {
		// Alternating pipes are never joined into one chunk.
		if i%2 == 0 {
			c.Offer(seam.JobStdout, []byte("o"))
		} else {
			c.Offer(seam.JobStderr, []byte("e"))
		}
	}
	cov, err := c.Finish(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if cov.RetainedBytes != writes || cov.DroppedBytes != 0 || len(cov.LossReasons) != 0 {
		t.Fatalf("small writes were dropped: %+v", cov)
	}
	if cov.ReservedChunks != writes || cov.ReservedBytes != writes*(1+seam.JobOutputChunkOverheadBytes) {
		t.Fatalf("chunks=%d reserved=%d; want %d chunks each charged its byte plus %d", cov.ReservedChunks, cov.ReservedBytes, writes, seam.JobOutputChunkOverheadBytes)
	}
}
