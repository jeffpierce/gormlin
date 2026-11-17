package conversation

import (
	"context"
	"os"
	"strings"
	"testing"
)

// A transcript torn by a crash at the pinned instant is cut back by the next
// append, which then writes inside the pinned length. A read under that pin
// fails closed instead of reading lines written after the instant; the next
// pin reads the repaired file.
func TestPinnedReadFailsClosedOnTranscriptTornAtThePin(t *testing.T) {
	ctx := context.Background()
	s, producer, manifest := retainedResultFixture(t, ctx, 64<<10)
	entry := manifest.Entries[0]
	child := entry.Accepted.ConversationID
	path, _, err := s.transcriptFiles.path(string(child))
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(`{"kind":"fact"`)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	files, err := s.archiveFiles()
	if err != nil {
		t.Fatal(err)
	}
	pinned, holder := withWorkReplayPin(ctx, files)
	if _, err = holder.get(); err != nil {
		t.Fatal(err)
	}
	if err = appendParentTurn(ctx, s, child, 1<<29); err != nil {
		t.Fatal(err)
	}
	origin := entry.Admission.WorkOriginID
	if _, _, err = s.scanRetainedWorkResults(pinned, origin, producer.identity, "", 100); err == nil || !strings.Contains(err.Error(), "incomplete line") {
		t.Fatalf("read under a pin of a torn transcript: %v", err)
	}
	page, _, err := s.scanRetainedWorkResults(ctx, origin, producer.identity, "", 100)
	if err != nil || len(page.Sources) != 1 {
		t.Fatalf("read of the repaired transcript: %+v %v", page, err)
	}
}
