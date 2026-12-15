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
	"github.com/jeffpierce/gormlin/internal/seam"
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

// A control reservation (control_reservation.go) freezes the envelope it will write and checks its size before
// the write. A frozen envelope of exactly the old accepted maximum is refused at reservation with its on-disk size,
// or it writes a file every reader takes. One byte under is reserved, written and read back.
func TestControlReservationNeverWritesAFileItsReadersRefuse(t *testing.T) {
	lowerFileBound(t)
	ctx := context.Background()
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
				id := fmt.Sprintf("control-%d", attempt)
				before, after := paddedControlFixture(t, s, id, a.next(tc.json))
				token, err := s.TryReserveControlWrite(ctx, before, after)
				if size, refused := sizeRefusal(t, err); refused {
					if !a.learn(tc.json+1, int(size)) {
						continue // the reservation's stamp was longer than the last one; aim again
					}
					if tc.json != oldMaximum {
						t.Fatalf("refused a %d-byte file at a %d-byte bound", size, boundTestLimit)
					}
					if kept, err := s.Read(id); err != nil || string(kept.Body) != string(before.Body) {
						t.Fatalf("refused reservation changed the envelope: %v", err)
					}
					s.Close()
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				frozen, _ := json.MarshalIndent(token.next, "", "  ")
				if !a.learn(tc.json, len(frozen)) {
					token.Close()
					continue // the reservation's stamp was shorter or longer than aimed; aim again
				}
				var notify func()
				err = token.WriteDeferred(&notify)
				if notify != nil {
					notify()
				}
				token.Close()
				if err != nil {
					t.Fatalf("reserved control write failed: %v", err)
				}
				readEnvelopeEveryWay(t, s, files, id)
				return
			}
			t.Fatal("no attempt reserved an envelope of the aimed size")
		})
	}
}

// paddedControlFixture writes a control job and returns it with its next control transition, both carrying the
// same pad field so the next envelope, stamped with a nine-digit UpdatedAt, is want bytes of JSON.
// A reservation stamps its own UpdatedAt, often shorter; see aim.
func paddedControlFixture(t *testing.T, s *Store, id string, want int) (Job, Job) {
	t.Helper()
	at := fullStamp
	record := seam.JobRecord{JobTarget: seam.JobTarget{JobID: seam.OpaqueID(id), JobAttemptID: "attempt"}, State: seam.JobRunning,
		JobStartIntent: seam.JobStartIntent{Producer: seam.JobProducer{PrincipalID: "principal", HostID: "host"}}, ControlRevision: 1, CreatedAt: at, UpdatedAt: at}
	action := seam.JobAction{Receipt: seam.JobActionReceipt{JobTarget: record.JobTarget, CommandID: "cmd", ReceiptID: "receipt", ActionOperationID: "op", TraceID: "trace", AdmittedRevision: 2, CreatedAt: at,
		Actor: seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "principal", HostID: "host"}}}, State: seam.JobActionAdmitted, UpdatedAt: at}
	type padded struct {
		controlBody
		Pad string `json:"pad"`
	}
	next := record
	next.CancelRequested, next.ControlRevision, next.UpdatedAt = true, 2, at.Add(time.Second)
	afterJob := func(pad string) Job {
		body, err := json.Marshal(padded{controlBody{Record: next, Anchor: &action}, pad})
		if err != nil {
			t.Fatal(err)
		}
		return Job{ID: id, Kind: "command", State: StateRunning, CreatedAt: at, UpdatedAt: fullStamp, Body: body}
	}
	pad := padFor(t, want, func(pad string) any { return afterJob(pad) })
	body, err := json.Marshal(padded{controlBody{Record: record}, pad})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(Job{ID: id, Kind: "command", State: StateRunning, CreatedAt: at, Body: body}); err != nil {
		t.Fatal(err)
	}
	before, archived, err := s.ReadRetained(id)
	if err != nil || archived {
		t.Fatalf("read fixture: %v %v", archived, err)
	}
	return before, afterJob(pad)
}

// A job sidecar (sidecar.go WriteSidecar) of exactly the old accepted maximum is refused at write with its on-disk
// size, or written and readable by ReadSidecar (sidecar_read.go). One byte under is written and read back.
func TestSidecarWriteNeverLeavesAFileItsReaderRefuses(t *testing.T) {
	lowerFileBound(t)
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "side", Kind: "command", State: StateRunning}); err != nil {
		t.Fatal(err)
	}
	build := func(pad string) any { return map[string]string{"pad": pad} }
	rel, err := s.sidecarPath("side", ReviewExt)
	if err != nil {
		t.Fatal(err)
	}

	err = s.WriteSidecar("side", ReviewExt, build(padFor(t, oldMaximum, build)))
	if size, refused := sizeRefusal(t, err); refused {
		if size != oldMaximum+1 {
			t.Fatalf("refused a %d-byte file", size)
		}
		noTempFiles(t, s.files, KindFolder("command"))
	} else if err != nil {
		t.Fatal(err)
	} else {
		var got map[string]string
		if err := s.ReadSidecar("side", ReviewExt, &got); err != nil {
			t.Fatalf("a sidecar body of exactly the old accepted maximum (%d bytes) was written and ReadSidecar refuses it: %v", oldMaximum, err)
		}
	}

	if err := s.WriteSidecar("side", ReviewExt, build(padFor(t, underBound, build))); err != nil {
		t.Fatalf("a sidecar whose file is exactly the bound was refused: %v", err)
	}
	if size := onDisk(t, s.files, rel); size != boundTestLimit {
		t.Fatalf("sidecar file %d bytes, want %d", size, boundTestLimit)
	}
	var got map[string]string
	if err := s.ReadSidecar("side", ReviewExt, &got); err != nil {
		t.Fatalf("a sidecar of exactly the bound does not read back: %v", err)
	}
}

// The active set (active_set_file.go: asetPersistLoop's WriteJSON of activeSetFile, read by loadActiveSetFile).
// The test drives that same write call with a document of each size and reads it with the loader itself.
func TestActiveSetFileNeverWritesAFileItsLoaderRefuses(t *testing.T) {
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
			s := &Store{files: files}
			build := func(pad string) any {
				return activeSetDoc{Version: activeSetVersion, SavedAt: fullStamp,
					Jobs: []Job{{ID: "a", Kind: "command", State: StateRunning, Title: "t" + pad, CreatedAt: fullStamp, UpdatedAt: fullStamp}}}
			}
			err = s.files.WriteJSON(activeSetFile, build(padFor(t, tc.json, build)))
			if size, refused := sizeRefusal(t, err); refused {
				if size != oldMaximum+1 || tc.json != oldMaximum {
					t.Fatalf("refused a %d-byte file", size)
				}
				if _, _, cause := s.loadActiveSetFile(); cause != "no active set file" {
					t.Fatalf("refused save left a file behind: %s", cause)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if jobs, _, cause := s.loadActiveSetFile(); cause != "" || len(jobs) != 1 {
				t.Fatalf("active set file the writer accepted is refused by its loader: %q", cause)
			}
		})
	}
}

// The DAG summary snapshot (dag_summary_refresh.go: the refresh's WriteJSON of dagSummaryFile, read back by
// loadDAGSummary). The test drives that same write call and reads it with loadDAGSummary itself.
func TestDAGSummaryNeverWritesASnapshotItsLoaderRefuses(t *testing.T) {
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
			s := &Store{files: files}
			build := func(pad string) any {
				return dagSummaryDoc{Version: dagSummaryVersion, Inventory: pad, Rows: []seam.DAGRunSummary{}}
			}
			inventory := padFor(t, tc.json, build)
			err = s.files.WriteJSON(dagSummaryFile, build(inventory))
			if size, refused := sizeRefusal(t, err); refused {
				if size != oldMaximum+1 || tc.json != oldMaximum {
					t.Fatalf("refused a %d-byte file", size)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.loadDAGSummary(inventory); err != nil {
				t.Fatalf("dag summary snapshot the writer accepted is refused by its loader: %v", err)
			}
		})
	}
}

// A replacement read-back (replace_reconcile.go) that finds the file over the bound keeps the real cause. It used
// to report "replacement read is unavailable: <nil>", because the size refusal had no error of its own.
func TestReplacementReadbackOverTheBoundKeepsItsCause(t *testing.T) {
	s, files, original := replacementFixture(t)
	lowerFileBound(t)
	name, err := files.Path("jobs/child/child.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(`"`+strings.Repeat("x", boundTestLimit)+`"`), 0o600); err != nil {
		t.Fatal(err)
	}
	confirmed, err := s.ConfirmActiveReplacement(context.Background(), original)
	if confirmed || !errors.Is(err, filestore.ErrOverFileBound) || strings.Contains(err.Error(), "<nil>") {
		t.Fatalf("over-bound read-back: confirmed=%v err=%v", confirmed, err)
	}
	if !strings.Contains(err.Error(), "jobs/child/child.json is over the 8192-byte file bound") {
		t.Fatalf("read-back refusal does not name the file and the bound: %v", err)
	}
}

// The aggregate control quota (control_reservation.go) still charges each reservation its body's bytes, as on main
// 067e4c241; only the per-file check counts the newline. Dot's repro on PR #59 was a 1,740-byte envelope with 1,740
// credits left; this fixture's smallest envelope is larger, so it runs the same case at 2,048: a 2,048-byte control
// envelope with exactly 2,048 credits left is admitted, and holds 2,048 credits until it closes.
func TestControlQuotaChargesTheBodyAsOnMain(t *testing.T) {
	const body = 2048
	ctx := context.Background()
	s := newFinalizationStore(t)
	var a aim
	for attempt := 0; attempt < 100; attempt++ {
		before, after := paddedControlFixture(t, s, fmt.Sprintf("quota-%d", attempt), a.next(body))
		s.controlMu.Lock()
		s.controlBytes = maxControlReservationBytes - body
		s.controlMu.Unlock()
		token, err := s.TryReserveControlWrite(ctx, before, after)
		if errors.Is(err, ErrControlReserveCapacity) && a.extra > 0 {
			// Padded for a shortfall this reservation's longer stamp didn't have, so its envelope is over body and
			// the credits rightly refuse it. Unpadded (the first attempt), the envelope is at most body bytes, so
			// a refusal there fails below: that is the quota charging more than the body. A refusal doesn't say
			// the envelope's size, so step the padding back one byte toward the common stamp.
			a.extra--
			continue
		}
		if err != nil {
			t.Fatalf("%d-byte control with %d credits left: %v", body, body, err)
		}
		frozen, _ := json.MarshalIndent(token.next, "", "  ")
		if !a.learn(body, len(frozen)) {
			token.Close()
			continue // the reservation's stamp was shorter than aimed; aim again
		}
		s.controlMu.Lock()
		count, held := s.controlCount, s.controlBytes
		s.controlMu.Unlock()
		token.Close()
		if count != 1 || held != maxControlReservationBytes {
			t.Fatalf("reservation holds %d credits in %d reservations, want %d in 1", held-(maxControlReservationBytes-body), count, body)
		}
		s.controlMu.Lock()
		held = s.controlBytes
		s.controlMu.Unlock()
		if held != maxControlReservationBytes-body {
			t.Fatalf("closing the reservation left %d credits held, want %d", held, maxControlReservationBytes-body)
		}
		return
	}
	t.Fatal("no attempt reserved an envelope of the aimed size")
}
