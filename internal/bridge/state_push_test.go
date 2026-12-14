package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type recordedPush struct {
	module  seam.ModuleName
	payload any
}

type pushChannel struct {
	mu    sync.Mutex
	posts []recordedPush
	err   error
}

func (c *pushChannel) PostToPage(module seam.ModuleName, _ string, payload any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.posts = append(c.posts, recordedPush{module, payload})
	return c.err
}
func (c *pushChannel) OnPageMessage(func(string, json.RawMessage)) {}

func (c *pushChannel) count() int { c.mu.Lock(); defer c.mu.Unlock(); return len(c.posts) }

func settle(t *testing.T, c *pushChannel, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if c.count() >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("posts = %d, want %d", c.count(), want)
}

func TestStatePublisherCoalescesAndAdvancesSequence(t *testing.T) {
	ch := &pushChannel{}
	p := newStatePublisher(ch, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	t.Cleanup(p.Close)
	for i := 0; i < 50; i++ {
		p.Changed(seam.StateTopicConversationFrames, "c1", int64(i))
	}
	settle(t, ch, 1)
	time.Sleep(2 * StatePushWindow)
	if ch.count() != 1 {
		t.Fatalf("a burst of 50 changes inside one window produced %d pushes, want 1", ch.count())
	}
	p.Changed(seam.StateTopicConversationFrames, "c1", 99)
	settle(t, ch, 2)
	first := ch.posts[0].payload.(outboundPayload).Inner.(seam.StateChanged)
	second := ch.posts[1].payload.(outboundPayload).Inner.(seam.StateChanged)
	if first.Sequence != 1 || first.Revision != 49 || second.Sequence != 2 || second.Revision != 99 {
		t.Fatalf("pushes = %+v then %+v, want sequence 1 (latest revision 49) then 2", first, second)
	}
	if ch.posts[0].module != seam.ModulePoll {
		t.Fatalf("module = %s, want poll", ch.posts[0].module)
	}
}

// A failed post is retained and posted again, so it is an INFO with its cause
// and will_retry=true, not an ERROR.
func TestStatePublisherLogsFailedPostAsRetried(t *testing.T) {
	var out bytes.Buffer
	ch := &pushChannel{err: errors.New("renderer gone")}
	p := newStatePublisher(ch, slog.New(slog.NewTextHandler(&out, nil)))
	p.Changed(seam.StateTopicConversationInbox, "c9", 0)
	settle(t, ch, 1)
	time.Sleep(20 * time.Millisecond)
	p.Close()
	line := out.String()
	if strings.Contains(line, "level=ERROR") || !strings.Contains(line, "level=INFO msg=state.push.failed") ||
		!strings.Contains(line, "topic=conversation.inbox") || !strings.Contains(line, "scope=c9") || !strings.Contains(line, "sequence=1") ||
		!strings.Contains(line, `cause="renderer gone"`) || !strings.Contains(line, "will_retry=true") {
		t.Fatalf("failed post log = %q, want INFO will_retry with topic, scope, sequence and cause", line)
	}
}
