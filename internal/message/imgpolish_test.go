package message

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPermanentGeneratedImageFailuresErrorOnceWithTrueCause(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{reasonImageReferenceInvalid, invalidImageReference(errors.New("bad ref fixture"))},
		{reasonImageStoreUnavailable, imageStoreUnavailable()},
		{objects.CodeTooLarge, &objects.Error{Code: objects.CodeTooLarge, Op: "read"}},
		{objects.CodeInvalid, &objects.Error{Code: objects.CodeInvalid, Op: "read"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&out, nil))
			a := &Authority{}
			for i := range 4 {
				req := seam.DispatchRequest{}
				req.Command.OperationID = seam.OpaqueID(fmt.Sprint(i))
				a.logGeneratedUnread(context.Background(), logger, req, generatedUnread{images: []unreadImage{classifyUnread("object", tc.err)}})
			}
			if strings.Count(out.String(), "level=ERROR") != 1 || strings.Contains(out.String(), "level=WARN") ||
				!strings.Contains(out.String(), "code="+tc.name) || strings.Contains(out.String(), "permissions") ||
				strings.Contains(out.String(), "bytes are not in the object store") {
				t.Fatalf("permanent failure must report its own cause, not missing-file or disk advice:\n%s", &out)
			}
		})
	}
}

func TestGeneratedImageOutageDoesNotCountInterleavedRedispatchTwice(t *testing.T) {
	var r generatedUnreadRecord
	u := generatedUnread{images: []unreadImage{{uri: "image", code: objects.CodeIO}}}
	for _, op := range []seam.OpaqueID{"a", "b", "a"} {
		if ev := r.record(op, u); len(ev.sustained) != 0 {
			t.Fatalf("two operations, with a redispatch, must not WARN: %+v", ev)
		}
	}
	if ev := r.record("c", u); len(ev.sustained) != 1 {
		t.Fatalf("third unique operation did not WARN: %+v", ev)
	}
	for _, op := range []seam.OpaqueID{"a", "d", "b", "d"} {
		if ev := r.record(op, u); len(ev.sustained) != 0 {
			t.Fatalf("repeated WARN: %+v", ev)
		}
	}
	ev := r.record("e", generatedUnread{read: []string{"image"}})
	if len(ev.recovered) != 1 || ev.recovered[0].operations != 4 {
		t.Fatalf("outage did not recover with exactly four distinct failing operations: %+v", ev)
	}
}

func TestGeneratedImageTemporaryChurnDoesNotPinUnwarnedEntries(t *testing.T) {
	var r generatedUnreadRecord
	fail := func(op seam.OpaqueID, uri string) unreadEvents {
		return r.record(op, generatedUnread{images: []unreadImage{{uri: uri, code: objects.CodeIO}}})
	}
	for i := range unreadRecordLimit {
		fail("fill", fmt.Sprintf("old-image-%d", i))
	}
	for i := range unreadRepeatWarnAt {
		ev := fail(seam.OpaqueID(fmt.Sprint(i)), "now-failing")
		want := 0
		if i == unreadRepeatWarnAt-1 {
			want = 1
		}
		if len(ev.sustained) != want {
			t.Fatalf("recent outage must reach WARN despite older one-off failures: observation %d %+v", i+1, ev)
		}
	}
	if got := len(r.outages); got > unreadRecordLimit {
		t.Fatalf("retained %d temporary objects beyond the tracking bound", got)
	}
}

// Only a new failed-operation observation can confirm the outage persisted;
// redelivery of a single failed operation is not another failed operation.
func TestGeneratedImageOutageWarnsAtThirtySecondsAcrossCauseChanges(t *testing.T) {
	var r generatedUnreadRecord
	now := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	fail := func(op seam.OpaqueID, when time.Time, cause string) unreadEvents {
		return r.recordAt(op, generatedUnread{images: []unreadImage{{uri: "image", code: objects.CodeIO, cause: cause}}}, when)
	}
	if ev := fail("a", now, "sharing violation"); len(ev.sustained) != 0 {
		t.Fatalf("one retryable read must not WARN: %+v", ev)
	}
	if ev := fail("a", now.Add(30*time.Second), "interrupted"); len(ev.sustained) != 0 {
		t.Fatalf("one redispatched operation must not WARN: %+v", ev)
	}
	if ev := fail("b", now.Add(31*time.Second), "I/O error"); len(ev.sustained) != 1 || ev.sustained[0].operations != 2 || ev.sustained[0].image.cause != "I/O error" {
		t.Fatalf("second failed operation after thirty seconds must WARN with current cause: %+v", ev)
	}
	if ev := fail("c", now.Add(7*time.Minute), "another cause"); len(ev.sustained) != 0 {
		t.Fatalf("cause change or inactivity is not a successful read: %+v", ev)
	}
	ev := r.recordAt("d", generatedUnread{read: []string{"image"}}, now.Add(8*time.Minute))
	if len(ev.recovered) != 1 || ev.recovered[0].operations != 3 {
		t.Fatalf("successful read must end the warned outage: %+v", ev)
	}
}
