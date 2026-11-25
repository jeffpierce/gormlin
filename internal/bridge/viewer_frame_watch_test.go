package bridge

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type frameWakeSink struct {
	mu    sync.Mutex
	scope []string
	after []int64
}

func (s *frameWakeSink) Changed(topic seam.StateTopic, scope string, revision int64) {
	if topic != seam.StateTopicConversationFrames {
		return
	}
	s.mu.Lock()
	s.scope, s.after = append(s.scope, scope), append(s.after, revision)
	s.mu.Unlock()
}

func framesReadEnvelope(t *testing.T, attachment, conversation string, revision int64) Envelope {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"attachment_id": attachment, "conversation_id": conversation,
		"attachment_revision": revision, "after_sequence": 7})
	if err != nil {
		t.Fatal(err)
	}
	return Envelope{Kind: KindQuery, SchemaVersion: SchemaConversationFrames, CorrelationID: "frames", Payload: payload}
}

func TestResumedAttachmentStartsStreamingOnItsFirstFramesRead(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	endpoint := &seam.SurfaceEndpoint{EndpointID: "viewer-endpoint"}
	stream := &viewerFrameStream{deps: Deps{Endpoint: endpoint}, ctx: ctx, cancel: cancel}
	sink := &frameWakeSink{}
	stream.enable(sink)

	// A resumed page never hydrates: its first frames read registers the watch from where the read ended.
	stream.watchFramesRead(framesReadEnvelope(t, "resumed", "chat", 3), seam.ConversationFramePage{ThroughSequence: 9}, log)
	if stream.watched.AttachmentID != "resumed" || stream.watched.ConversationID != "chat" || stream.watched.AttachmentRevision != 3 ||
		stream.watched.Endpoint != *endpoint || stream.after != 9 {
		t.Fatalf("watch after a resumed frames read = %#v after %d", stream.watched, stream.after)
	}
	if len(sink.scope) != 1 || sink.scope[0] != "chat" || sink.after[0] != 9 {
		t.Fatalf("wake after registering = %v %v, want one wake of chat after 9", sink.scope, sink.after)
	}

	// A background tab polling its own frames must not take the stream off the chat being watched.
	stream.watchFramesRead(framesReadEnvelope(t, "background", "other", 1), seam.ConversationFramePage{ThroughSequence: 40}, log)
	if stream.watched.AttachmentID != "resumed" || stream.after != 9 || len(sink.scope) != 1 {
		t.Fatalf("a second attachment's read moved the watch: %#v after %d wakes %d", stream.watched, stream.after, len(sink.scope))
	}
}

func TestFramesReadWithoutAnAttachmentRegistersNothing(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream := &viewerFrameStream{deps: Deps{Endpoint: &seam.SurfaceEndpoint{EndpointID: "viewer-endpoint"}}, ctx: ctx, cancel: cancel}
	stream.watchFramesRead(framesReadEnvelope(t, "", "chat", 1), seam.ConversationFramePage{ThroughSequence: 5}, log)
	if stream.watched.AttachmentID != "" {
		t.Fatalf("registered %#v from a read with no attachment", stream.watched)
	}
}
