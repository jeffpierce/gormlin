package joboutput

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// chunked cuts one stream's text into log lines the size a capture writes.
func chunked(source seam.JobOutputSource, text string) []piece {
	var pieces []piece
	for data := []byte(text); len(data) > 0; {
		n := min(len(data), seam.JobOutputChunkBytes)
		pieces = append(pieces, piece{source, data[:n]})
		data = data[n:]
	}
	return pieces
}

// pageText reads one page and joins its parts, which must all be retained output.
func pageText(t *testing.T, s *Store, target seam.JobTarget, cursor int64, size int) string {
	t.Helper()
	page, err := s.Read(context.Background(), seam.JobOutputQuery{JobTarget: target, Cursor: cursor, MaxBytes: size})
	if err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	for _, part := range page.Parts {
		if part.Gap {
			t.Fatalf("gap %d-%d in fully retained output", part.Start, part.End)
		}
		got.Write(part.Data)
	}
	return got.String()
}

// cutStrings are outputs whose credential lies more than a redaction context
// past the start of the quoted string or line it follows.
func cutStrings() map[string]string {
	return map[string]string{
		"plain":            `{"note":"` + strings.Repeat("a", 300<<10) + `", "cookie":"fixture"}` + "\n",
		"escape at window": `{"note":"` + strings.Repeat(`\"`, 150<<10) + `", "cookie":"fixture"}` + "\n",
		"minified":         `{"rows":[` + strings.Repeat(`{"id":1,"name":"row","tags":["a","b"]},`, 12000) + `{"access_token":"fixture"}]}` + "\n",
	}
}

// Reproduced by the review of 1777380b2: a quoted string longer than the
// redaction context ends just before a small JSON credential. The window of a
// page inside the credential starts inside that string, so the string's
// closing quote reads as an opening one, every later quote is paired wrongly,
// and the key is not recognised. The page must still mask every byte the whole
// stream masks. This is the bounded window, which output over
// exactRedactionBytes gets.
func TestWindowedPageMasksAJSONCredentialAfterAStringLongerThanTheContext(t *testing.T) {
	windowedRedaction(t)
	for name, text := range cutStrings() {
		t.Run(name, func(t *testing.T) {
			want, _ := diag.RedactTextPreservingLength(text)
			at := strings.Index(text, "fixture")
			if want[at:at+7] != "*******" {
				t.Fatal("the redactor did not mask the planted credential in the whole stream; this test would prove nothing")
			}
			r := newCaptureRig(t)
			target := r.writeClosed(chunked(seam.JobStdout, text))
			if got := pageText(t, r.out, target, int64(at), 7); got != "*******" {
				t.Fatalf("a page inside the credential returned %q; the whole stream masks all seven bytes", got)
			}
			// Every page, from every chunk start: no byte the whole stream masks comes back unmasked.
			for cursor := 0; cursor < len(text); cursor += seam.JobOutputChunkBytes {
				got := pageText(t, r.out, target, int64(cursor), seam.JobOutputQueryBytes)
				for i := range got {
					if want[cursor+i] != text[cursor+i] && got[i] == text[cursor+i] {
						t.Fatalf("page at %d returned byte %d unmasked; the whole stream masks it", cursor, cursor+i)
					}
				}
			}
		})
	}
}

// Output no larger than a job could keep before the 1 GiB guard is not read
// through a window at all: each page is exactly those bytes of the whole stream
// masked in one piece, whatever lies between a credential's start and the page.
// The last case was reproduced by the second review of 0aa5382c8: a label
// followed by a value longer than the window, read 400 KiB in, came back raw.
func TestSmallOutputPagesAreExactlyTheWholeStreamMasked(t *testing.T) {
	cases := cutStrings()
	cases["value longer than the window"] = "PASSWORD=" + strings.Repeat("A", 700<<10) + "\nplain line\n"
	cases["quoted value longer than the window"] = `{"privatekey":"` + strings.Repeat("k e y ", 60<<10) + `"}` + "\nplain line\n"
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			want, _ := diag.RedactTextPreservingLength(text)
			if want == text {
				t.Fatal("the redactor masked nothing in the whole stream; this test would prove nothing")
			}
			r := newCaptureRig(t)
			target := r.writeClosed(chunked(seam.JobStdout, text))
			for cursor := 0; cursor < len(text); cursor += 3 * seam.JobOutputChunkBytes / 2 { // on and off chunk edges
				got := pageText(t, r.out, target, int64(cursor), seam.JobOutputQueryBytes)
				if got != want[cursor:cursor+len(got)] {
					t.Fatalf("page at %d is not those bytes of the whole stream masked in one piece", cursor)
				}
			}
		})
	}
}

// Reproduced by the second review of edfab7b64: a closed log rewritten in
// place after a read, at the same size with its modification time put back,
// kept reading from the remembered copy. Base failed that read. The line is
// damaged away from the log's end, so nothing about its size, time or last
// byte changes.
func TestClosedLogDamagedInPlaceAfterAReadFailsTheNextRead(t *testing.T) {
	r := newCaptureRig(t)
	target := r.writeClosed([]piece{{seam.JobStdout, []byte("aaaa")}, {seam.JobStderr, []byte("bbbb")}})
	if got := pageText(t, r.out, target, 0, seam.JobOutputQueryBytes); got != "aaaabbbb" {
		t.Fatalf("first read = %q", got)
	}
	if got := pageText(t, r.out, target, 0, seam.JobOutputQueryBytes); got != "aaaabbbb" {
		t.Fatalf("second read of the untouched log = %q", got) // from the remembered copy
	}
	path, err := r.h.Files.Path(logPath(target))
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	damaged := strings.Replace(string(data), `"end":4`, `"end":5`, 1)
	if damaged == string(data) || len(damaged) != len(data) {
		t.Fatal("the fixture did not damage the first line in place")
	}
	if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if cov, err := r.out.Inspect(context.Background(), target); err == nil {
		t.Fatalf("inspect passed a closed capture whose log was damaged in place: %+v", cov)
	}
	if page, err := r.out.Read(context.Background(), seam.JobOutputQuery{JobTarget: target}); err == nil {
		t.Fatalf("read passed a closed capture whose log was damaged in place: %+v", page)
	}
}

// Reproduced by the review of 1777380b2: a closed log that was checked once and then
// lost the end of its last line, at the same size and modification time, must
// not keep reading as complete.
func TestClosedLogTornAfterItWasCheckedIsAnError(t *testing.T) {
	r := newCaptureRig(t)
	target := r.writeClosed([]piece{{seam.JobStdout, []byte("a")}, {seam.JobStdout, []byte("b")}})
	if _, err := r.out.Read(context.Background(), seam.JobOutputQuery{JobTarget: target}); err != nil {
		t.Fatalf("read with the log whole: %v", err) // also remembers the check
	}
	path, err := r.h.Files.Path(logPath(target))
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] = ' ' // the final newline: the last line is now torn
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if cov, err := r.out.Inspect(context.Background(), target); err == nil {
		t.Fatalf("inspect passed a closed capture whose log is torn: %+v", cov)
	}
	if page, err := r.out.Read(context.Background(), seam.JobOutputQuery{JobTarget: target}); err == nil {
		t.Fatalf("read passed a closed capture whose log is torn: %+v", page)
	}
}
