package conversation

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Queued items come back after a restart in their original order, except the
// settled one; an edit replaces content and keeps the place; a torn last line
// is skipped; the file is only appended to while items are open and is
// emptied when the last one settles.
func TestInboxQueueLogReplayAfterRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "context", "inbox_queue.jsonl")
	log := &inboxQueueLog{path: path}
	const conv = "conv-inbox"
	now := time.Now().UTC()
	mk := func(id string, n int) seam.InboxItem {
		return seam.InboxItem{ItemID: seam.OpaqueID(id), ConversationID: conv, Origin: "operator", Content: seam.TextContent(id),
			State: "pending", ArrivalSequence: int64(n), CreatedAt: now.Add(time.Duration(n) * time.Second)}
	}
	for i, id := range []string{"a", "b", "c", "d", "e"} {
		if err := log.queued(replayQueueLine(mk(id, i+1), &inboxReplay{Kind: "operator"})); err != nil {
			t.Fatal(err)
		}
	}
	edited := mk("e", 5)
	edited.Content = seam.TextContent("e edited")
	if err := log.queued(replayQueueLine(edited, &inboxReplay{Kind: "operator"})); err != nil {
		t.Fatal(err)
	}
	if _, err := log.settled("b", "removed"); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.WriteString(`{"op":"queued","item_id":"torn`)
	_ = file.Close()

	lines, read := (&inboxQueueLog{path: path}).takeReplay()
	if read.err != nil || read.settled != 1 || read.skipped != 1 || len(lines) != 4 {
		t.Fatalf("read=%+v lines=%+v", read, lines)
	}
	if lines[0].ItemID != "a" || lines[1].ItemID != "c" || lines[2].ItemID != "d" || lines[3].ItemID != "e" ||
		lines[3].Item.Content.Blocks[0].Text != "e edited" || lines[3].Item.ConversationID != conv {
		t.Fatalf("restored items = %+v", lines)
	}
	reopened := &inboxQueueLog{path: path}
	again, read := reopened.takeReplay()
	if len(again) != 4 || read.lines != 8 {
		t.Fatalf("the file changed while items were open: read=%+v lines=%d", read, len(again))
	}
	for _, id := range []seam.OpaqueID{"a", "c", "d", "e"} {
		if _, err := reopened.settled(id, "delivered"); err != nil {
			t.Fatal(err)
		}
	}
	if info, err := os.Stat(path); err != nil || info.Size() != 0 {
		t.Fatalf("the file was not emptied when the last item settled: info=%v err=%v", info, err)
	}
}
