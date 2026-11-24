package bridge

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// attachClock anchors the attach timeline. processStart is this package's
// load time (the host process start, to within init); hostReadyNanos is the
// last time the page was told the host is ready (0 until noteHostReady runs).
var attachClock = struct {
	processStart   time.Time
	hostReadyNanos atomic.Int64
}{processStart: time.Now()}

// noteHostReady records the moment gormlin.host.ready.v1 was posted to the
// page. Router.PostReady calls it; until it does, receipts say -1.
func noteHostReady() { attachClock.hostReadyNanos.Store(time.Now().UnixNano()) }

func msSinceHostReady() int64 {
	at := attachClock.hostReadyNanos.Load()
	if at == 0 {
		return -1
	}
	return time.Since(time.Unix(0, at)).Milliseconds()
}

type countWriter struct{ n int }

func (c *countWriter) Write(p []byte) (int, error) { c.n += len(p); return len(p), nil }

// wireBytes is the size of the JSON the page receives for payload.
func wireBytes(payload any) int {
	var c countWriter
	if err := json.NewEncoder(&c).Encode(payload); err != nil {
		return -1
	}
	return c.n
}

// logAttachServed is the one receipt for a served conversation.hydrate: who
// attached, what the snapshot held, and where the time went (queue = waiting
// for admission to start, read = building the reply).
func logAttachServed(log *slog.Logger, reply seam.ConversationHydrationReply, payload any, queue, read time.Duration) {
	if !log.Enabled(context.Background(), slog.LevelInfo) {
		return
	}
	messages := len(reply.Transcript.Messages)
	items := 0
	hasOlder := false
	if reply.History != nil {
		items = len(reply.History.Items)
		hasOlder = reply.History.OlderCursor != ""
		for _, item := range reply.History.Items {
			messages += len(item.Entries)
		}
	}
	active := []string{}
	for _, d := range reply.Dispatches {
		if d.Active {
			active = append(active, string(d.OperationID))
		}
	}
	log.Info("conversation attach served", "module", string(seam.ModuleBridge), "receipt", true,
		"conversation_id", reply.Transcript.ConversationID, "attachment_id", reply.Attachment.AttachmentID,
		"ms_since_host_ready", msSinceHostReady(), "ms_since_process_start", time.Since(attachClock.processStart).Milliseconds(),
		"snapshot_sequence", reply.SnapshotSequence, "pending_frames", len(reply.PendingFrames),
		"active_operation_ids", active, "transcript_messages", messages,
		"history_source", historySource(reply.History != nil), "history_items", items, "has_older", hasOlder,
		"queue_ms", queue.Milliseconds(), "read_ms", read.Milliseconds(), "bytes", wireBytes(payload))
}

// logAttachRefused names a hydrate that did not produce a snapshot, so a chat
// that never loads has a cause in the log.
func logAttachRefused(log *slog.Logger, env Envelope, err error, queue, read time.Duration) {
	var q seam.ConversationHydrateRequest
	_ = json.Unmarshal(env.Payload, &q)
	log.Warn("conversation attach refused", "module", string(seam.ModuleBridge),
		"conversation_id", q.ConversationID, "attachment_id", q.AttachmentID, "history_source", historySource(q.PagedHistory),
		"ms_since_host_ready", msSinceHostReady(), "cause", typedCode(err, seam.CodeRouteUnavailable), "error", err.Error(),
		"queue_ms", queue.Milliseconds(), "read_ms", read.Milliseconds())
}

func historySource(paged bool) string {
	if paged {
		return "paged"
	}
	return "legacy_v1"
}
