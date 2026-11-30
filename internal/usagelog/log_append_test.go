package usagelog

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestFailedHeldFlushRefusesRequiredLineWithoutHoldingIt(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	l := New(files, nil)
	line := testRequestLine()
	files.SetAppendAfterWriteHook(func(string) error { return errors.New("injected post-write failure") })
	if written, err := l.Append(line); err != nil || written {
		t.Fatalf("append = %v, %v", written, err)
	}
	files.SetReadJSONLHook(func(string) error { return errors.New("injected verification read failure") })
	charge := Line{Kind: KindCharge, At: line.At, Charge: &seam.SubscriptionChargeEvidence{CommandID: seam.OpaqueID("charge-1")}}
	if err := l.AppendRequired(charge); err == nil {
		t.Fatal("required line passed failed held flush")
	}
	if len(l.held) != 1 || l.held[0].line.Kind != KindRequest {
		t.Fatalf("held queue=%+v, required line must not be queued", l.held)
	}
}

func TestHeldBoundReportsUncertainAndDefinitelyUnwrittenTruthfully(t *testing.T) {
	for _, uncertain := range []bool{true, false} {
		t.Run(map[bool]string{true: "uncertain_present", false: "definitely_unwritten"}[uncertain], func(t *testing.T) {
			files, err := filestore.New(t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			var output bytes.Buffer
			l := New(files, slog.New(slog.NewTextHandler(&output, nil)))
			first := testRequestLine()
			if uncertain {
				if err := files.AppendJSONL(Path(first.At), first); err != nil {
					t.Fatal(err)
				}
			}
			l.hold(first, errors.New("injected refusal"), uncertain)
			for i := 1; i < maxHeldLines; i++ {
				line := testRequestLine()
				line.Request = &Request{Attempt: seam.OpaqueID("attempt" + string(rune('a'+i))), Operation: "operation"}
				l.hold(line, errors.New("injected refusal"), false)
			}
			l.hold(testRequestLine(), errors.New("injected refusal"), false)
			got := output.String()
			if uncertain {
				if !strings.Contains(got, "already in history") || strings.Contains(got, "this usage line is lost from history") {
					t.Fatalf("uncertain line receipt=%s", got)
				}
			} else if !strings.Contains(got, "this usage line is lost from history") {
				t.Fatalf("definite loss receipt=%s", got)
			}
		})
	}
}

func TestUncertainHoldSaysLineMayOrMayNotHaveLanded(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	l := New(files, slog.New(slog.NewTextHandler(&output, nil)))
	l.hold(testRequestLine(), errors.New("injected sync failure"), true)
	receipt := output.String()
	if !strings.Contains(receipt, "may or may not be in the month file") || strings.Contains(receipt, "is not in the month file") {
		t.Fatalf("uncertain hold receipt=%s", receipt)
	}
}

func TestHeldLineDecisionNamesWhatIsKnown(t *testing.T) {
	for _, tc := range []struct {
		uncertain bool
		decision  string
		forbidden string
	}{
		{true, "decision=uncertain", "decision=not_written"},
		{false, "decision=not_written", "decision=uncertain"},
	} {
		files, err := filestore.New(t.TempDir(), nil)
		if err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		l := New(files, slog.New(slog.NewTextHandler(&output, nil)))
		l.hold(testRequestLine(), errors.New("injected refusal"), tc.uncertain)
		receipt := output.String()
		if !strings.Contains(receipt, tc.decision) || strings.Contains(receipt, tc.forbidden) {
			t.Fatalf("uncertain=%v receipt=%s", tc.uncertain, receipt)
		}
		if lost := strings.Contains(receipt, "lost if Gormlin exits first"); lost == tc.uncertain {
			t.Fatalf("uncertain=%v shutdown wording wrong: %s", tc.uncertain, receipt)
		}
	}
}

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
