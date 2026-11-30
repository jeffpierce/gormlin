package usagelog

import (
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func testRequestLine() Line {
	return Line{Kind: KindRequest, At: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC), Request: &Request{Attempt: "attempt-1", Operation: "operation-1"}}
}

func TestUncertainHeldLineAlreadyOnDiskIsNotAppendedAgain(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	l := New(files, slog.New(slog.NewTextHandler(io.Discard, nil)))
	line := testRequestLine()
	fail := true
	files.SetAppendAfterWriteHook(func(string) error {
		if fail {
			fail = false
			return errors.New("injected sync failure")
		}
		return nil
	})
	if written, err := l.Append(line); err != nil || written {
		t.Fatalf("uncertain append = written %v err %v", written, err)
	}
	files.SetAppendAfterWriteHook(nil)
	next := line
	next.Request = &Request{Attempt: seam.OpaqueID("attempt-2"), Operation: seam.OpaqueID("operation-2")}
	if written, err := l.Append(next); err != nil || !written {
		t.Fatalf("retry append = written %v err %v", written, err)
	}
	count := 0
	if err := files.ReadJSONL(Path(line.At), func([]byte) error { count++; return nil }); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("got %d lines, want uncertain line plus next line exactly once", count)
	}
}

func TestRequiredAppendDoesNotHoldFailedLine(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	l := New(files, nil)
	files.SetAppendAfterWriteHook(func(string) error { return errors.New("injected failure") })
	// A fully written uncertain line is reconciled from the file and is saved.
	if err := l.AppendRequired(testRequestLine()); err != nil {
		t.Fatalf("landed line was refused: %v", err)
	}
}
