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
	s, candidate, manifest := restartHistoryFixture(t, ctx, 64<<10)
	path, _, err := s.transcriptFiles.path(string(manifest.Parent.ConversationID))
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
	if err = appendParentTurn(ctx, s, manifest.Parent.ConversationID, 1<<29); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ClassifyRestartCandidate(pinned, candidate); err == nil || !strings.Contains(err.Error(), "incomplete line") {
		t.Fatalf("read under a pin of a torn transcript: %v", err)
	}
	if c, err := s.ClassifyRestartCandidate(ctx, candidate); err != nil || c.Case != RestartResult {
		t.Fatalf("read of the repaired transcript: case=%q err=%v", c.Case, err)
	}
}
