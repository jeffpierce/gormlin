package runartifacts

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type expiringTranscriptTargets struct {
	cancel context.CancelFunc
	loads  int
	truthTranscripts
}

func (e *expiringTranscriptTargets) ResolveRunTranscriptTargets(context.Context, seam.OpaqueID) ([]seam.RunTranscriptTarget, error) {
	return []seam.RunTranscriptTarget{
		{RunID: "r", ConversationID: "conv0001", StandingAgentID: "a"},
		{RunID: "r", ConversationID: "conv0002", StandingAgentID: "a"},
	}, nil
}
func (*expiringTranscriptTargets) ValidateRunTranscriptTarget(context.Context, seam.RunTranscriptTarget) error {
	return nil
}
func (e *expiringTranscriptTargets) ArtifactTranscript(_ context.Context, c seam.ConversationCoordinate) (seam.ConversationCoordinate, int64, error) {
	e.loads++
	e.cancel()
	return c, 0, context.DeadlineExceeded
}

func TestTranscriptDeadlineStopsTargetsWithoutConversationWarning(t *testing.T) {
	s, _, _ := stateStore(t, "completed")
	var logs bytes.Buffer
	s.log = slog.New(slog.NewTextHandler(&logs, nil))
	prior := []seam.RunArtifactIssue{
		{Source: "transcripts", Identity: "conv0001", Code: "source_read_failed"},
		{Source: "transcripts", Identity: "conv0002", Code: "transcript_too_large"},
	}
	s.setTranscriptIssues("r", prior)
	ctx, cancel := context.WithCancel(context.Background())
	targets := &expiringTranscriptTargets{cancel: cancel}
	s.transcripts, s.transcriptTargets = targets, targets
	err := s.CaptureRunTranscripts(ctx, "r")
	if !errors.Is(err, context.DeadlineExceeded) || targets.loads != 1 {
		t.Fatalf("transcript loop did not stop on the reader deadline: loads=%d err=%v", targets.loads, err)
	}
	if strings.Contains(logs.String(), `level=WARN msg="run transcript evidence unavailable"`) {
		t.Fatalf("context expiry became a per-conversation WARN:\n%s", logs.String())
	}
	if got := s.transcriptIssues("r"); !reflect.DeepEqual(got, prior) {
		t.Fatalf("deadline published a partial issue list: got %#v, want prior full list %#v", got, prior)
	}
}
