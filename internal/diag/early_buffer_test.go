package diag

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// The early logger's records reach the file when it opens, with the logger's own attrs, in order, and the
// logger keeps reaching the file after that.
func TestEarlyBufferReplaysIntoFileSinkThenPassesThrough(t *testing.T) {
	buffer := NewEarlyBuffer(2)
	early := slog.New(New(buffer.Handler())).With("session_id", "s1")
	early.Warn("first", "module", "cli")
	early.Error("second", "module", "cli")
	early.Warn("third", "module", "cli") // beyond the bound
	var file bytes.Buffer
	out := buffer.ReplayInto(slog.NewTextHandler(&file, &slog.HandlerOptions{Level: slog.LevelDebug}))
	if out.Written != 2 || out.Dropped != 1 || out.Failed != 0 {
		t.Fatalf("replay = %+v", out)
	}
	early.Warn("after open", "module", "singleinstance")
	text := file.String()
	first, second, after := strings.Index(text, "msg=first"), strings.Index(text, "msg=second"), strings.Index(text, `msg="after open"`)
	if first < 0 || second < first || after < second || strings.Contains(text, "msg=third") {
		t.Fatalf("records missing or out of order:\n%s", text)
	}
	if strings.Count(text, "session_id=s1") != 3 || strings.Count(text, AttrEarly+"=true") != 2 {
		t.Fatalf("logger attrs or early marker wrong:\n%s", text)
	}
	if again := buffer.ReplayInto(slog.NewTextHandler(&file, nil)); again != (EarlyReplay{}) {
		t.Fatalf("second replay wrote %+v", again)
	}
}
