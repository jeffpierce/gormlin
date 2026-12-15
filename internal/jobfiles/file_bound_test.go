package jobfiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// boundTestLimit stands in for filestore.MaxFileBytes (256 MiB) so these tests reach the bound with small files.
// The bound is process-wide: none of these tests may run in parallel (jobfiles has no parallel tests).
const boundTestLimit = 8 << 10

// oldMaximum is the largest JSON body the writers accepted before the fix: exactly the bound. Its file, with the
// newline the writer adds, is one byte over. underBound is the largest body whose file is exactly the bound.
const (
	oldMaximum = boundTestLimit
	underBound = boundTestLimit - 1
)

func lowerFileBound(t *testing.T) {
	t.Helper()
	t.Cleanup(filestore.SetFileBoundForTest(boundTestLimit))
}

// fullStamp formats with all nine fraction digits, the widest a write's time.Now stamp can be. A write's own stamp
// is often shorter (RFC3339Nano drops trailing zeros, and Windows clocks tick in 100 ns, so their stamps never have
// more than seven digits), which makes the file a few bytes smaller than aimed. The tests that go through such a
// write learn the shortfall from each attempt and aim again with a new job id (see aim).
// aim tracks how many bytes to add to a target so a write that stamps its own time lands on it.
type aim struct{ extra int }

// next is the size to build the fixture at for a file of want bytes.
func (a *aim) next(want int) int { return want + a.extra }

// learn records a write that produced got bytes when want was aimed at; it reports whether got hit want.
func (a *aim) learn(want, got int) bool {
	a.extra += want - got
	return got == want
}

var fullStamp = time.Date(2026, 12, 8, 5, 0, 0, 123456789, time.UTC)

// padFor returns the pad that makes the indented JSON of build(pad) exactly want bytes.
func padFor(t *testing.T, want int, build func(pad string) any) string {
	t.Helper()
	empty, err := json.MarshalIndent(build(""), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if want < len(empty) {
		t.Fatalf("a %d-byte target is under the %d-byte empty document", want, len(empty))
	}
	pad := strings.Repeat("x", want-len(empty))
	if got, _ := json.MarshalIndent(build(pad), "", "  "); len(got) != want {
		t.Fatalf("padded document is %d bytes, want %d", len(got), want)
	}
	return pad
}

// sizeRefusal is the on-disk size a typed size refusal names, and whether err is one.
func sizeRefusal(t *testing.T, err error) (int64, bool) {
	t.Helper()
	var bound *filestore.FileBoundError
	if !errors.As(err, &bound) {
		return 0, false
	}
	if !errors.Is(err, filestore.ErrOverFileBound) || bound.Bound != boundTestLimit || bound.Read {
		t.Fatalf("size refusal names the wrong bound or side: %+v", *bound)
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("%d bytes on disk", bound.Bytes)) ||
		!strings.Contains(err.Error(), fmt.Sprintf("%d-byte file bound", boundTestLimit)) {
		t.Fatalf("size refusal does not say the measured size and the bound: %v", err)
	}
	return bound.Bytes, true
}

func onDisk(t *testing.T, files *filestore.Store, rel string) int64 {
	t.Helper()
	abs, err := files.Path(rel)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

func noTempFiles(t *testing.T, files *filestore.Store, folder string) {
	t.Helper()
	abs, err := files.Path(folder)
	if err != nil {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(filepath.Join(abs, ".*.tmp"))
	if len(matches) != 0 {
		t.Fatalf("a refused write left temp files: %v", matches)
	}
}

// envelopeAt is a command job whose envelope, stamped with a full nine-digit UpdatedAt, is want bytes of JSON.
func envelopeAt(t *testing.T, id string, want int) Job {
	t.Helper()
	build := func(pad string) Job {
		body, _ := json.Marshal(map[string]string{"pad": pad})
		return Job{ID: id, Kind: "command", State: StateRunning, CreatedAt: fullStamp, UpdatedAt: fullStamp, Body: body}
	}
	return build(padFor(t, want, func(pad string) any { return build(pad) }))
}

// readEnvelopeEveryWay reads id back through each envelope reader: Read (read_offlock), ReadActiveExact
// (active_exact_read), ScanRetained (retained_scan_list), and a reopened store's List (index_build).
func readEnvelopeEveryWay(t *testing.T, s *Store, files *filestore.Store, id string) {
	t.Helper()
	if _, err := s.Read(id); err != nil {
		t.Fatalf("Read refuses an envelope its writer accepted: %v", err)
	}
	if _, err := s.ReadActiveExact(id); err != nil {
		t.Fatalf("ReadActiveExact refuses an envelope its writer accepted: %v", err)
	}
	seen := false
	if _, err := s.ScanRetained(context.Background(), func(entry RetainedEntry) error {
		if entry.ID == id {
			seen = true
			if entry.Problem != "" || entry.Err != nil {
				return fmt.Errorf("retained scan: %s: %v", entry.Problem, entry.Err)
			}
		}
		return nil
	}); err != nil || !seen {
		t.Fatalf("ScanRetained refuses an envelope its writer accepted (seen %v): %v", seen, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(files, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	jobs, err := reopened.List("command")
	if err != nil {
		t.Fatalf("reopened List: %v", err)
	}
	for _, job := range jobs {
		if job.ID == id {
			return
		}
	}
	t.Fatalf("after reopen, the index build lost an envelope its writer accepted (%d jobs listed)", len(jobs))
}

// A job envelope (write.go PrepareJSON, prechecked by envelopeSize in write_inflight.go) of exactly the old accepted
// maximum is refused at write with its on-disk size, or written and readable by every envelope reader. One byte
// under, its file is exactly the bound and every reader takes it.
func TestEnvelopeWriteNeverLeavesAFileItsReadersRefuse(t *testing.T) {
	lowerFileBound(t)
	for _, tc := range []struct {
		name string
		json int
	}{{"old accepted maximum", oldMaximum}, {"file exactly the bound", underBound}} {
		t.Run(tc.name, func(t *testing.T) {
			files, err := filestore.New(t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			s := New(files, nil)
			var a aim
			for attempt := 0; attempt < 100; attempt++ {
				id := fmt.Sprintf("bound-%d", attempt)
				err := s.Write(envelopeAt(t, id, a.next(tc.json)))
				if size, refused := sizeRefusal(t, err); refused {
					if !a.learn(tc.json+1, int(size)) {
						continue // the write's stamp was longer than the last one; aim again
					}
					if tc.json != oldMaximum {
						t.Fatalf("refused a %d-byte file at a %d-byte bound", size, boundTestLimit)
					}
					if _, err := s.Read(id); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("refused envelope is readable or broken: %v", err)
					}
					noTempFiles(t, files, KindFolder("command"))
					s.Close()
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if !a.learn(tc.json+1, int(onDisk(t, files, EnvelopePath("command", id, false)))) {
					continue // the write's stamp was shorter or longer than aimed; aim again
				}
				readEnvelopeEveryWay(t, s, files, id)
				return
			}
			t.Fatal("no attempt wrote a file of the aimed size")
		})
	}
}
