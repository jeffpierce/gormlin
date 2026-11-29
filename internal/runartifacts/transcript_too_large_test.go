package runartifacts

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// hugeTranscripts serves the run's two targets; "first" encodes to more than objects.MaxSize, as Friday
// 2026-11-27's Main chat (232.7 MB) does for the runs it parented.
type hugeTranscripts struct {
	truthTranscripts
	loads int
}

func (h *hugeTranscripts) LoadTranscript(ctx context.Context, id seam.OpaqueID) (seam.Transcript, error) {
	h.loads++
	if id == "first" {
		return seam.Transcript{
			Conversation: seam.Conversation{ConversationID: id, StandingAgentID: "a", HeadID: "head", Generation: 1},
			Entries:      []seam.TranscriptEntry{{MessageID: seam.OpaqueID(strings.Repeat("x", int(objects.MaxSize)+1))}},
		}, nil
	}
	return h.truthTranscripts.LoadTranscript(ctx, id)
}

// A finished run whose transcript is too large to copy is recorded with a transcript_too_large issue and a receipt,
// not left pending: before 2026-11-29 it was decoded and refused again at every start, and each time warned
// 'run transcript evidence unavailable' with only '*objects.Error' for a cause.
func TestFinishedRunWithATranscriptTooLargeToCopyIsRecordedOnce(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	sources := &stateSources{state: "completed"}
	logs := &bytes.Buffer{}
	first, _ := startedStore(root, sources, slog.New(slog.NewTextHandler(logs, nil)))
	reader := &hugeTranscripts{}
	first.transcripts, first.transcriptTargets = reader, reader

	out, err := first.RefreshRunEvidence(ctx, "r")
	if err != nil || !out.Recorded || out.Pending != "" {
		t.Fatalf("a run whose only failure cannot change was not recorded: %+v %v\n%s", out, err, logs.String())
	}
	text := logs.String()
	if strings.Contains(text, "level=WARN") {
		t.Fatalf("a transcript that is too large to copy warned; it is a receipt:\n%s", text)
	}
	if !strings.Contains(text, "run transcript evidence not copied") || !strings.Contains(text, "objects_code=too_large") || !strings.Contains(text, "conversation_id=first") {
		t.Fatalf("no receipt naming the conversation and the object store's too_large refusal:\n%s", text)
	}
	got := truthQuery(t, first)
	found := false
	for _, issue := range got.Issues {
		found = found || (issue.Identity == "first" && issue.Code == "transcript_too_large")
	}
	if !found {
		t.Fatalf("the Board does not show the too-large transcript as an issue: %+v", got.Issues)
	}
	if len(got.Files) != 1 {
		t.Fatalf("the other transcript should still be exported: %d files", len(got.Files))
	}

	second, _ := startedStore(root, sources, slog.New(slog.NewTextHandler(io.Discard, nil)))
	again := &hugeTranscripts{}
	second.transcripts, second.transcriptTargets = again, again
	if out, err := second.RefreshRunEvidence(ctx, "r"); err != nil || !out.Unchanged || again.loads != 0 {
		t.Fatalf("the next start exported it again: %+v %v, transcripts loaded %d times", out, err, again.loads)
	}
}
