package message

import (
	"context"
	"fmt"
	"io/fs"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// flakyObjects fails every read with the object store's io code while down
// is set (a sharing violation, as a virus scanner holding the file gives).
type flakyObjects struct{ down atomic.Bool }

func (f *flakyObjects) Read(_ context.Context, ref objects.Ref) ([]byte, error) {
	if f.down.Load() {
		return nil, &objects.Error{Code: objects.CodeIO, Op: "read",
			Cause: &fs.PathError{Op: "open", Path: "objects/x", Err: syscall.Errno(32)}}
	}
	return make([]byte, ref.Size), nil
}

func unreadURI(tag string) string {
	return "gormlin-objects://sha256/" + tag[:2] + "/" + tag[2:4] + "/" + tag + strings.Repeat("0", 64-len(tag))
}

// jeff:215 (Error = "this shit broke"): a stored image that is gone is one
// ERROR for the life of the process, the first time it is found, whatever
// conversation or operation carries it, and never a WARN.
func TestMissingGeneratedImageErrorsOncePerProcess(t *testing.T) {
	authority, adapter, log, request := unreadTestSetup(t, nil)
	missing := unreadURI("abcd")
	for _, conversation := range []seam.OpaqueID{"conv-a", "conv-b"} {
		for i := 1; i <= 5; i++ {
			req := request(seam.OpaqueID(fmt.Sprintf("%s-op-%d", conversation, i)), missing, 4096)
			req.Command.ConversationID = conversation
			if _, _, err := authority.hydrateImages(context.Background(), adapter, req, false); err != nil {
				t.Fatalf("a history image must never refuse the turn: %v", err)
			}
		}
	}
	text := log.String()
	if got := strings.Count(text, "level=ERROR"); got != 1 {
		t.Fatalf("%d ERROR lines, want exactly 1:\n%s", got, text)
	}
	if strings.Contains(text, "level=WARN") {
		t.Fatalf("a missing object must not WARN:\n%s", text)
	}
	for _, want := range []string{"stored object is lost", "object_uri=" + missing, "code=missing", "conversation_id=conv-a", "account_id=acct-openai"} {
		if !strings.Contains(text, want) {
			t.Fatalf("ERROR lacks %q:\n%s", want, text)
		}
	}
	if got := strings.Count(text, "could not be read; its note is sent instead"); got != 10 {
		t.Fatalf("%d per-request INFO lines, want 10", got)
	}
}

// gormlin:284: a temporary read failure (io) is a WARN with its cause once
// per outage, on the third operation that hits it, never an ERROR; a good
// read ends the outage with an INFO, and a new outage may WARN again.
func TestTemporaryUnreadWarnsOncePerOutageThenRecovers(t *testing.T) {
	reader := &flakyObjects{}
	authority, adapter, log, request := unreadTestSetup(t, reader)
	uri := unreadURI("beef")
	run := func(op string) {
		t.Helper()
		if _, _, err := authority.hydrateImages(context.Background(), adapter, request(seam.OpaqueID(op), uri, 64), false); err != nil {
			t.Fatalf("%s: %v", op, err)
		}
	}
	const warnMsg = `msg="message: earlier generated image keeps failing to read"`
	const recoveredMsg = `msg="message: earlier generated image reads again"`
	count := func(s string) int { return strings.Count(log.String(), s) }
	reader.down.Store(true)
	for i, op := range []string{"op-1", "op-1", "op-2", "op-3", "op-4", "op-5"} {
		run(op)
		want := 0
		if i >= 3 {
			want = 1
		}
		if got := count(warnMsg); got != want {
			t.Fatalf("after %s: %d WARN, want %d:\n%s", op, got, want, log.String())
		}
	}
	if count("level=ERROR") != 0 || !strings.Contains(log.String(), "code=io") || !strings.Contains(log.String(), "os_error=") {
		t.Fatalf("io must WARN with its cause and never ERROR:\n%s", log.String())
	}
	reader.down.Store(false)
	run("op-6")
	run("op-7")
	if got := count(recoveredMsg); got != 1 {
		t.Fatalf("%d recovery INFO lines, want 1:\n%s", got, log.String())
	}
	reader.down.Store(true)
	for _, op := range []string{"op-8", "op-9", "op-10"} {
		run(op)
	}
	if got := count(warnMsg); got != 2 {
		t.Fatalf("a second outage: %d WARN in all, want 2:\n%s", got, log.String())
	}
}

// When the record is full it stops taking objects, says so once, and never
// reports an object it already reported.
func TestUnreadRecordSaturatesWithoutRepeats(t *testing.T) {
	var r generatedUnreadRecord
	lost := func(uri string) generatedUnread {
		return generatedUnread{images: []unreadImage{{uri: uri, code: objects.CodeMissing}}}
	}
	for i := 0; i < unreadRecordLimit; i++ {
		if ev := r.record("op-fill", lost(fmt.Sprint("u", i))); len(ev.lost) != 1 || ev.saturated {
			t.Fatalf("object %d: %+v", i, ev)
		}
	}
	saturations := 0
	for op := 0; op < 5; op++ {
		for _, uri := range []string{"u0", "u4095", "new-1", "new-2"} {
			ev := r.record(seam.OpaqueID(fmt.Sprint("op-", op)), lost(uri))
			if len(ev.lost) != 0 || len(ev.sustained) != 0 {
				t.Fatalf("op %d %s reported again past the cap: %+v", op, uri, ev)
			}
			if ev.saturated {
				saturations++
			}
		}
	}
	if saturations != 1 {
		t.Fatalf("%d saturation notices, want 1", saturations)
	}
}
