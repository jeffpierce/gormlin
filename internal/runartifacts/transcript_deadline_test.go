package runartifacts

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type expiringTranscriptTargets struct {
	cancel context.CancelFunc
	loads  int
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
func (e *expiringTranscriptTargets) LoadTranscript(context.Context, seam.OpaqueID) (seam.Transcript, error) {
	e.loads++
	e.cancel()
	return seam.Transcript{}, context.DeadlineExceeded
}

func TestTranscriptDeadlineStopsTargetsWithoutConversationWarning(t *testing.T) {
	s, _, _ := stateStore(t, "completed")
	var logs bytes.Buffer
	s.log = slog.New(slog.NewTextHandler(&logs, nil))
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
}
