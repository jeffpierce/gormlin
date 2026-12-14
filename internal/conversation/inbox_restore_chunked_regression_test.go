package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type restoreFixture struct {
	t  *testing.T
	f  *TranscriptFiles
	id string
}

func newRestoreFixture(t *testing.T) *restoreFixture {
	t.Helper()
	f, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &restoreFixture{t: t, f: f, id: "restore-regression"}
}

// queue writes a queued inbox line into the transcript, as versions before
// the inbox queue log did; transcripts on disk still hold them.
func (s *restoreFixture) queue(id string, seq int64, content string) {
	s.t.Helper()
	item := seam.InboxItem{ItemID: seam.OpaqueID(id), ConversationID: seam.OpaqueID(s.id), Origin: "operator",
		Content: seam.TextContent(content), State: "pending", ArrivalSequence: seq, CreatedAt: time.Now().UTC()}
	if err := s.f.AppendFact(context.Background(), s.id, factInboxQueue, replayQueueLine(item, nil)); err != nil {
		s.t.Fatal(err)
	}
}

// TestLiteSummaryLeavesTheFirstTurnOutOfTheHead: a summary is made from a
// file's head and its newest lines. The first turn's admission and queued
// item precede the first message line, but their result and settlement follow
// it; when the newest lines do not reach back to them, a head that kept the
// opening lines summarized a closed turn as open, and boot recovery failed the
// transcript looking for lines the summary promised.
func TestLiteSummaryLeavesTheFirstTurnOutOfTheHead(t *testing.T) {
	for _, queued := range []bool{false, true} { // most transcripts open with the admission; some with the queued item
		t.Run(fmt.Sprintf("queued=%v", queued), func(t *testing.T) { liteSummaryFirstTurnCase(t, queued) })
	}
}

func liteSummaryFirstTurnCase(t *testing.T, queued bool) {
	ctx := context.Background()
	s := newRestoreFixture(t)
	var items []seam.InboxItem
	if queued {
		s.queue("a", 1, "a")
		items = []seam.InboxItem{{ItemID: "a", Boundary: "turn_start", Sequence: 1}}
	}
	accepted, err := json.Marshal(seam.Accepted{Envelope: seam.Envelope{OperationID: "op1"}, ConversationID: seam.OpaqueID(s.id),
		State: seam.AcceptanceAccepted, InboxItems: items})
	if err != nil {
		t.Fatal(err)
	}
	admission, err := s.f.AppendAdmission(ctx, s.id, "op1", 1, accepted, seam.AcceptedOrigin{Kind: "local-gui"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.f.AppendMessage(ctx, Message{MessageID: "m1", ConversationID: s.id, Content: json.RawMessage(`{"blocks":[]}`)}, 1, "user", "op1"); err != nil {
		t.Fatal(err)
	}
	payload, err := interruptedResultPayload(s.id, AdmissionLine{OperationID: "op1", Generation: 1, Accepted: accepted, EntryID: admission.EntryID}, interruptedStop{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.f.AppendResult(ctx, s.id, "op1", 1, payload, nil, nil); err != nil {
		t.Fatal(err)
	}
	if queued {
		if err = s.f.AppendFact(ctx, s.id, factInboxQueue, inboxQueueLine{Op: inboxLineSettle, ItemID: "a"}); err != nil {
			t.Fatal(err)
		}
	}
	filler := strings.Repeat("x", 8<<10)
	for i := 0; i < 2*liteTailBytes/len(filler); i++ { // push the closing lines out of the tail
		if err = s.f.AppendFact(ctx, s.id, "test_filler", filler); err != nil {
			t.Fatal(err)
		}
	}
	forgetSummary(s.f.root, s.id) // a booting process holds no summary: it is made from the head and tail
	files, err := NewTranscriptFiles(s.f.root)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := files.summaries(ctx)
	if err != nil || len(entries) != 1 {
		t.Fatalf("summary entries=%d err=%v", len(entries), err)
	}
	if sum := entries[0].sum; sum.Lines >= 67 {
		t.Fatalf("summary read %d lines; the closing lines must lie outside the head and tail", sum.Lines)
	}
	// The summary no longer lists open admissions or waiting messages, and
	// boot no longer recovers them from transcripts: queued messages come
	// back from the inbox queue log (inbox_restore_boot.go) and a cut-off
	// turn is read from the window (transcript_interrupted_turns.go). What
	// the summary is made from must still hold no line of the closed first
	// turn, whose closing lines it never reads.
	path, transcriptID, err := files.path(s.id)
	if err != nil {
		t.Fatal(err)
	}
	lite, err := readTranscriptLite(path, s.id, transcriptID)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range lite.ordered {
		if line.OperationID == "op1" || line.Fact == factInboxQueue {
			t.Fatalf("closed first turn read without its closing lines: kind=%s fact=%s operation=%s", line.Kind, line.Fact, line.OperationID)
		}
	}
}
