package usagelog

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func exitLog(t *testing.T) (*Log, *filestore.Store, *bytes.Buffer) {
	t.Helper()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	return New(files, slog.New(slog.NewTextHandler(&output, nil))), files, &output
}

// One line that cannot be written must not take the ones behind it along, and
// is named once, with how long it waited and why.
func TestExitTriesEveryHeldLineAndNamesTheLostOne(t *testing.T) {
	l, files, output := exitLog(t)
	bad := Line{Kind: KindBilling, At: testRequestLine().At, Billing: &seam.BillingReport{ID: "report-1"}}
	l.hold(bad, errors.New("injected refusal"), true)
	l.held[0].at = time.Now().Add(-time.Minute)
	l.hold(testRequestLine(), errors.New("injected refusal"), false)
	files.SetReadJSONLHook(func(string) error { return errors.New("injected read failure") })
	output.Reset()
	count, err := l.WriteHeldAtExit(5 * time.Second)
	if err != nil || count != (ExitCount{Written: 1, Unconfirmed: 1}) {
		t.Fatalf("exit = %+v, %v; want one written and one unconfirmed", count, err)
	}
	var lines []string
	for _, line := range strings.Split(output.String(), "\n") {
		if strings.Contains(line, "level=ERROR") {
			lines = append(lines, line)
		}
	}
	if len(lines) != 1 {
		t.Fatalf("error lines = %q, want one", lines)
	}
	for _, want := range []string{"report_id=report-1", "held_ms=60", "decision=uncertain", "injected read failure"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("error line lacks %q: %s", want, lines[0])
		}
	}
	files.SetReadJSONLHook(nil)
	if found, err := files.ContainsJSONL(Path(testRequestLine().At), testRequestLine()); err != nil || !found {
		t.Fatalf("the line behind the lost one: found %v, %v", found, err)
	}
}

// A disk that never answers must not keep Gormlin from closing; the line in
// flight and the one that never got its turn are both reported.
func TestExitStopsWaitingForAStuckWrite(t *testing.T) {
	l, files, output := exitLog(t)
	l.hold(testRequestLine(), errors.New("injected refusal"), true)
	l.hold(testRequestLine(), errors.New("injected refusal"), false)
	stuck := make(chan struct{})
	files.SetReadJSONLHook(func(string) error { <-stuck; return errors.New("released") })
	output.Reset()
	done := make(chan ExitCount, 1)
	var exitErr error
	go func() {
		count, err := l.WriteHeldAtExit(100 * time.Millisecond)
		exitErr = err
		done <- count
	}()
	select {
	case count := <-done:
		if count != (ExitCount{Lost: 1, Unconfirmed: 1}) {
			t.Fatalf("exit = %+v, want one lost and one unconfirmed", count)
		}
		if !errors.Is(exitErr, ErrStillWriting) {
			t.Fatalf("exit error = %v, want ErrStillWriting", exitErr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("exit waits for a stuck write")
	}
	if got := strings.Count(output.String(), "level=ERROR"); got != 2 {
		t.Fatalf("error lines = %d, want 2: %s", got, output.String())
	}
	// The stuck write keeps the log, so no other write runs beside it.
	if l.mu.TryLock() {
		t.Fatal("the log was free while a write was still running")
	}
	close(stuck)
	if written, err := l.Append(testRequestLine()); err != nil || !written {
		t.Fatalf("append after the stuck write ended = %v, %v", written, err)
	}
}

// After the last write the profile may belong to another process, so a writer
// that comes later must not reach the month file, nor lose its line silently.
func TestExitClosesTheLogForLaterWriters(t *testing.T) {
	l, files, output := exitLog(t)
	if written, err := l.Append(testRequestLine()); err != nil || !written {
		t.Fatalf("append = %v, %v", written, err)
	}
	if _, err := l.WriteHeldAtExit(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	lines := func() (n int) {
		if err := files.ReadJSONL(Path(testRequestLine().At), func([]byte) error { n++; return nil }); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for name, late := range map[string]func() error{
		"Append": func() error {
			written, err := l.Append(testRequestLine())
			if written {
				t.Error("Append says the line was written")
			}
			return err
		},
		"AppendRequired": func() error { return l.AppendRequired(testRequestLine()) },
	} {
		output.Reset()
		if err := late(); !errors.Is(err, ErrClosed) {
			t.Errorf("%s = %v, want ErrClosed", name, err)
		}
		if n := lines(); n != 1 || len(l.held) != 0 {
			t.Errorf("%s: lines in the month file = %d, held = %d; want 1 and 0", name, n, len(l.held))
		}
		log := output.String()
		if strings.Count(log, "level=ERROR") != 1 || !strings.Contains(log, "attempt_id="+string(testRequestLine().Attempt)) || !strings.Contains(log, "lost from history") {
			t.Errorf("%s: want one ERROR naming the lost line: %s", name, log)
		}
	}
}

// A writer that outlived its own shutdown wait still has the log.
func TestExitStopsWaitingForAWriterThatNeverReturned(t *testing.T) {
	l, _, _ := exitLog(t)
	l.mu.Lock()
	defer l.mu.Unlock()
	done := make(chan error, 1)
	go func() { _, err := l.WriteHeldAtExit(50 * time.Millisecond); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrStillWriting) {
			t.Fatalf("exit error = %v, want ErrStillWriting", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("exit waits for a writer that never returns")
	}
}
