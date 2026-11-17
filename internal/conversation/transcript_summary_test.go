package conversation

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// summaryFixture writes, through the transcript writers, three conversations
// whose start passes have nothing to do (a message queued and settled, a turn
// admitted and given its result) and a rollover link between two more.
func summaryFixture(t *testing.T, root string) []string {
	t.Helper()
	ctx := context.Background()
	files, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	ids := []string{"sum-a", "sum-b", "sum-c"}
	for _, id := range ids {
		for _, fact := range []struct {
			name  string
			value any
		}{{factRoot, ConversationRoot{StandingAgentID: "agent", CreatedAt: at}}, {factHead, makeHead(id, id+"-h0", 0, "", at)},
			{factMeta, ConversationMeta{Title: "T " + id, TitleSource: "operator", Revision: 1, RootID: id}}} {
			if err = files.AppendFact(ctx, id, fact.name, fact.value); err != nil {
				t.Fatal(err)
			}
		}
	}
	item := seam.InboxItem{ItemID: "sum-b-item", ConversationID: "sum-b", Origin: "operator", Content: seam.TextContent("hi"), State: "pending", CreatedAt: at}
	if err = files.AppendFact(ctx, "sum-b", factInboxQueue, inboxQueueLine{Op: inboxLineQueue, ItemID: item.ItemID, Item: &item}); err != nil {
		t.Fatal(err)
	}
	if err = appendInboxSettledContext(ctx, files, "sum-b", item.ItemID, "test"); err != nil {
		t.Fatal(err)
	}
	accepted, _ := json.Marshal(seam.Accepted{Envelope: seam.Envelope{OperationID: "sum-c-op"}})
	if _, err = files.AppendAdmission(ctx, "sum-c", "sum-c-op", 0, accepted, seam.AcceptedOrigin{Kind: "local-gui"}); err != nil {
		t.Fatal(err)
	}
	result, err := interruptedResultPayload("sum-c", AdmissionLine{OperationID: "sum-c-op", Accepted: accepted}, interruptedStop{})
	if err == nil {
		_, err = files.AppendResult(ctx, "sum-c", "sum-c-op", 0, result, nil, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	d := retainedRolloverCoordinate(t, files, "sum-d")
	e := retainedRolloverCoordinate(t, files, "sum-e")
	retainedRolloverLink(t, files, "sum-de", d, e)
	return append(ids, "sum-d", "sum-e")
}

// summaryStart is one start over root in a fresh process: no summary is held
// in memory, the start passes and the list run, and it returns the
// transcripts parsed, the list facts (or error text) by conversation and the
// view it used.
func summaryStart(t *testing.T, root string, ids []string) (int, map[string]string, *TranscriptFiles) {
	t.Helper()
	summaryBooks.Delete(summaryBookKey(root))
	summaryBooks.Delete(summaryBookKey(filepath.Join(root, archiveFolder)))
	ctx := context.Background()
	files, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	isolateRolloverHub(t)
	s := &Store{log: slog.New(slog.NewTextHandler(io.Discard, nil)), currentEndpoint: &seam.SurfaceEndpoint{}}
	if err = s.rebuildCommittedRollovers(ctx, files); err != nil {
		t.Fatal(err)
	}
	if err = s.rebuildPolicyHolds(ctx, files); err != nil {
		t.Fatal(err)
	}
	if settled, failed, err := files.SettleUnfinishedAdmissions(ctx, nil); err != nil || settled != 0 || failed != 0 {
		t.Fatalf("admission sweep: settled=%d failed=%d err=%v", settled, failed, err)
	}
	if items, _, failed, err := files.UnclaimedInboxItems(ctx); err != nil || len(items) != 0 || failed != 0 {
		t.Fatalf("inbox restore: items=%d failed=%d err=%v", len(items), failed, err)
	}
	list := map[string]string{}
	for _, id := range ids {
		facts, err := files.conversationFacts(ctx, seam.OpaqueID(id), nil)
		raw, _ := json.Marshal(facts)
		list[id] = string(raw)
		if err != nil {
			list[id] = "error: " + err.Error()
		}
	}
	return files.startParses().parsed, list, files
}

// parsedFacts is the list facts of each conversation read by parsing its
// transcript, the way the list read them before summaries.
func parsedFacts(t *testing.T, files *TranscriptFiles, ids []string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, id := range ids {
		path, transcriptID, err := files.path(id)
		if err != nil {
			t.Fatal(err)
		}
		state, err := readTranscriptFile(path, id, transcriptID, false)
		if err != nil {
			t.Fatal(err)
		}
		facts, err := factsOfState(seam.OpaqueID(id), state)
		raw, _ := json.Marshal(facts)
		out[id] = string(raw)
		if err != nil {
			out[id] = "error: " + err.Error()
		}
	}
	return out
}

// A start whose summaries describe every transcript parses none of them, and
// its list is the list parsing every transcript gives.
func TestStartWithCurrentSummariesParsesNoTranscript(t *testing.T) {
	root := t.TempDir()
	ids := summaryFixture(t, root)
	parsed, list, files := summaryStart(t, root, ids)
	if parsed != 0 {
		t.Fatalf("a start with current summaries parsed %d transcripts: %v", parsed, files.startParses().parsedBy)
	}
	want := parsedFacts(t, files, ids)
	for _, id := range ids {
		if list[id] != want[id] {
			t.Fatalf("%s from its summary:\n%s\nfrom its transcript:\n%s", id, list[id], want[id])
		}
	}
}

// A transcript changed without its summary (a line written by a process that
// stopped before saving the summary) is the one transcript the next start
// parses; a damaged summary is made again from its transcript with the same
// facts; the start after that parses nothing.
func TestChangedTranscriptIsTheOneParsed(t *testing.T) {
	root := t.TempDir()
	ids := summaryFixture(t, root)
	_, before, files := summaryStart(t, root, ids)

	path, transcriptID, err := files.path("sum-a")
	if err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(ConversationMeta{Title: "renamed", TitleSource: "operator", Revision: 2, RootID: "sum-a"})
	line, _ := json.Marshal(transcriptFileLine{Version: transcriptFileVersion, EntryID: "sum-a-renamed", Kind: factKinds, Fact: factMeta,
		ConversationID: "sum-a", TranscriptID: transcriptID, At: time.Now().UTC(), Value: meta})
	out, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err == nil {
		_, err = out.Write(append(line, '\n'))
		err = closeAfter(err, out)
	}
	if err != nil {
		t.Fatal(err)
	}
	parsed, list, files := summaryStart(t, root, ids)
	if parsed != 1 || files.startParses().rebuiltBy["summary_changed"] != 1 {
		t.Fatalf("one changed transcript: parsed %d, %v", parsed, files.startParses().parsedBy)
	}
	var facts conversationFacts
	if err = json.Unmarshal([]byte(list["sum-a"]), &facts); err != nil || facts.Title != "renamed" {
		t.Fatalf("the changed transcript's title: %q %v", facts.Title, err)
	}

	damaged, err := files.summaryPath("sum-b")
	if err == nil {
		err = os.WriteFile(damaged, []byte("{not a summary"), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	parsed, list, files = summaryStart(t, root, ids)
	if parsed != 1 || files.startParses().rebuiltBy["summary_unreadable"] != 1 || list["sum-b"] != before["sum-b"] {
		t.Fatalf("damaged summary: parsed %d %v; facts %s, before %s", parsed, files.startParses().parsedBy, list["sum-b"], before["sum-b"])
	}
	if parsed, _, files = summaryStart(t, root, ids); parsed != 0 {
		t.Fatalf("the start after the rebuilds parsed %d: %v", parsed, files.startParses().parsedBy)
	}
}

func closeAfter(err error, f *os.File) error {
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}
