package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The Kind/Schema constants and Outbound come from envelope.go. This file
// previously carried test-only stand-ins for them, written while the
// envelope leaf was an unbuilt sibling; the wave-2 join removed the
// stand-ins and asserts against the real outboundPayload shape.
type pageSinkPost struct {
	kind    string
	payload any
}

type pageSinkChannel struct {
	mu    sync.Mutex
	posts []pageSinkPost
	err   error
}

func (c *pageSinkChannel) PostToPage(_ seam.ModuleName, kind string, payload any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.posts = append(c.posts, pageSinkPost{kind: kind, payload: payload})
	return c.err
}

func (*pageSinkChannel) OnPageMessage(func(string, json.RawMessage)) {}

func (c *pageSinkChannel) snapshot() []pageSinkPost {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]pageSinkPost(nil), c.posts...)
}

type pageSinkLogHandler struct {
	mu      sync.Mutex
	records []slog.Record
}

func (*pageSinkLogHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *pageSinkLogHandler) Handle(_ context.Context, record slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, record.Clone())
	return nil
}

func (h *pageSinkLogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *pageSinkLogHandler) WithGroup(string) slog.Handler      { return h }

func (h *pageSinkLogHandler) snapshot() []slog.Record {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]slog.Record(nil), h.records...)
}

func pageSinkRecordAttrs(record slog.Record) map[string]slog.Value {
	attrs := make(map[string]slog.Value)
	record.Attrs(func(attr slog.Attr) bool {
		attrs[attr.Key] = attr.Value
		return true
	})
	return attrs
}

func pageSinkEnvelope(t *testing.T, post pageSinkPost) outboundPayload {
	t.Helper()
	envelope, ok := post.payload.(outboundPayload)
	if !ok {
		t.Fatalf("payload type = %T, want outboundPayload", post.payload)
	}
	return envelope
}

func TestPageSinkPostsAcceptedStreamsAndResultInOrder(t *testing.T) {
	channel := new(pageSinkChannel)
	logs := new(pageSinkLogHandler)
	sink := NewPageSink(channel, "page-correlation", slog.New(logs))

	accepted := seam.Accepted{Envelope: seam.Envelope{
		OperationID: "op-1",
		TraceID:     "trace-1",
	}}
	deltaContent := seam.TextContent("hello")
	streams := []seam.StreamEvent{
		{Envelope: seam.Envelope{OperationID: "op-1", TraceID: "trace-1"}, Sequence: 0, EventType: seam.StreamMessageStarted},
		{Envelope: seam.Envelope{OperationID: "op-1", TraceID: "trace-1"}, Sequence: 1, EventType: seam.StreamContentDelta, Delta: &deltaContent},
		{Envelope: seam.Envelope{OperationID: "op-1", TraceID: "trace-1"}, Sequence: 2, EventType: seam.StreamMessageCompleted, Terminal: true},
	}
	result := seam.Result{Envelope: seam.Envelope{
		OperationID: "op-1",
		TraceID:     "trace-1",
	}, Outcome: seam.OutcomeCompleted}

	// Stream posts carry the page-wire view (sink.go pageStreamView): every
	// envelope field as marshalled, with delta FLATTENED to the page schema
	// (frontend/src/bridge/schemas.ts StreamDelta) — asserted field-wise here
	// because the view is a map, not the seam struct. Wave-4 join: the
	// verbatim-event assertion this test used to make protected exactly the
	// shape the page's contracted parser rejects.
	streamCheck := func(eventType string, sequence float64, delta any) func(*testing.T, any) {
		return func(t *testing.T, inner any) {
			t.Helper()
			raw, err := json.Marshal(inner)
			if err != nil {
				t.Fatal(err)
			}
			var view map[string]any
			if err := json.Unmarshal(raw, &view); err != nil {
				t.Fatalf("stream payload %T does not encode as an object: %v", inner, err)
			}
			if got := view["event_type"]; got != eventType {
				t.Errorf("event_type = %v, want %v", got, eventType)
			}
			if got := view["sequence"]; got != sequence {
				t.Errorf("sequence = %v, want %v", got, sequence)
			}
			if got := view["operation_id"]; got != "op-1" {
				t.Errorf("operation_id = %v, want op-1", got)
			}
			if !reflect.DeepEqual(view["delta"], delta) {
				t.Errorf("delta = %#v, want %#v", view["delta"], delta)
			}
		}
	}
	deepEqualCheck := func(want any) func(*testing.T, any) {
		return func(t *testing.T, inner any) {
			t.Helper()
			if !reflect.DeepEqual(inner, NormalizeWire(want)) {
				t.Errorf("payload = %#v, want %#v", inner, want)
			}
		}
	}

	calls := []struct {
		name   string
		call   func() error
		schema string
		check  func(*testing.T, any)
		seq    *int64
	}{
		{name: "accepted", call: func() error { return sink.Accepted(accepted) }, schema: SchemaMessageAccepted, check: deepEqualCheck(accepted)},
		{name: "stream 0", call: func() error { return sink.Emit(streams[0]) }, schema: SchemaMessageStream, check: streamCheck("message.started", 0, nil), seq: int64Ptr(0)},
		{name: "stream 1", call: func() error { return sink.Emit(streams[1]) }, schema: SchemaMessageStream, check: streamCheck("content.delta", 1, map[string]any{"text": "hello"}), seq: int64Ptr(1)},
		{name: "stream 2", call: func() error { return sink.Emit(streams[2]) }, schema: SchemaMessageStream, check: streamCheck("message.completed", 2, nil), seq: int64Ptr(2)},
		{name: "result", call: func() error { return sink.Result(result) }, schema: SchemaMessageResult, check: deepEqualCheck(result)},
	}

	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.call(); err != nil {
				t.Fatalf("call() error = %v, want nil", err)
			}
		})
	}

	posts := channel.snapshot()
	if len(posts) != len(calls) {
		t.Fatalf("recorded posts = %d, want %d", len(posts), len(calls))
	}
	for i, tc := range calls {
		if posts[i].kind != string(KindEvent) {
			t.Errorf("post %d kind = %q, want %q", i, posts[i].kind, KindEvent)
		}
		envelope := pageSinkEnvelope(t, posts[i])
		if envelope.SchemaVersion != tc.schema {
			t.Errorf("post %d schema_version = %q, want %q", i, envelope.SchemaVersion, tc.schema)
		}
		if envelope.CorrelationID != "page-correlation" {
			t.Errorf("post %d correlation_id = %q, want page-correlation", i, envelope.CorrelationID)
		}
		tc.check(t, envelope.Inner)
	}

	records := logs.snapshot()
	if len(records) != len(calls) {
		t.Fatalf("debug records = %d, want %d", len(records), len(calls))
	}
	for i, tc := range calls {
		if records[i].Level != slog.LevelDebug {
			t.Errorf("debug record %d level = %s, want DEBUG", i, records[i].Level)
		}
		attrs := pageSinkRecordAttrs(records[i])
		if got := attrs["schema"].String(); got != tc.schema {
			t.Errorf("debug record %d schema = %q, want %q", i, got, tc.schema)
		}
		if got := attrs["bytes"].Int64(); got <= 0 {
			t.Errorf("debug record %d bytes = %d, want positive", i, got)
		}
		gotSeq, hasSeq := attrs["sequence"]
		if tc.seq == nil {
			if hasSeq {
				t.Errorf("debug record %d has sequence = %d, want absent", i, gotSeq.Int64())
			}
		} else if !hasSeq || gotSeq.Int64() != *tc.seq {
			t.Errorf("debug record %d sequence = %v, want %d", i, gotSeq, *tc.seq)
		}
	}
}

func TestPageSinkPostsError(t *testing.T) {
	channel := new(pageSinkChannel)
	sink := NewPageSink(channel, "correlation", slog.New(slog.NewTextHandler(io.Discard, nil)))
	ev := seam.ErrorEvent{Envelope: seam.Envelope{OperationID: "op-error", TraceID: "trace-error"}}

	if err := sink.Error(ev); err != nil {
		t.Fatalf("Error() error = %v, want nil", err)
	}
	posts := channel.snapshot()
	if len(posts) != 1 {
		t.Fatalf("recorded posts = %d, want 1", len(posts))
	}
	envelope := pageSinkEnvelope(t, posts[0])
	if envelope.SchemaVersion != SchemaMessageError {
		t.Fatalf("schema_version = %q, want %q", envelope.SchemaVersion, SchemaMessageError)
	}
	if !reflect.DeepEqual(envelope.Inner, NormalizeWire(ev)) {
		t.Fatalf("payload = %#v, want %#v", envelope.Inner, ev)
	}
}

func TestPageSinkPostFailureIsBestEffortAndErrors(t *testing.T) {
	postErr := errors.New("page unavailable")
	channel := &pageSinkChannel{err: postErr}
	logs := new(pageSinkLogHandler)
	sink := NewPageSink(channel, "correlation", slog.New(logs))
	ev := seam.StreamEvent{
		Envelope: seam.Envelope{OperationID: "op-failed", TraceID: "trace-failed"},
		Sequence: 7,
	}

	if err := sink.Emit(ev); err != nil {
		t.Fatalf("Emit() error = %v, want nil", err)
	}
	if got := sink.PostFailures(); got != 1 {
		t.Fatalf("PostFailures() = %d, want 1", got)
	}
	if got := len(channel.snapshot()); got != 1 {
		t.Fatalf("recorded posts = %d, want 1 attempted post", got)
	}

	records := logs.snapshot()
	if len(records) != 1 {
		t.Fatalf("log records = %d, want 1 error", len(records))
	}
	record := records[0]
	if record.Level != slog.LevelError {
		t.Fatalf("log level = %s, want ERROR", record.Level)
	}
	attrs := pageSinkRecordAttrs(record)
	want := map[string]string{
		"module":     string(seam.ModuleBridge),
		"op_id":      "op-failed",
		"trace_id":   "trace-failed",
		"schema":     SchemaMessageStream,
		"error_type": fmt.Sprintf("%T", postErr),
	}
	for key, wantValue := range want {
		if got := attrs[key].String(); got != wantValue {
			t.Errorf("error %s = %q, want %q", key, got, wantValue)
		}
	}
	gotErr, ok := attrs["error"].Any().(error)
	if !ok || gotErr.Error() != postErr.Error() {
		t.Errorf("error field = %#v, want %v", attrs["error"].Any(), postErr)
	}
}

func TestPageSinkClosedChannelIsInfoPageClosed(t *testing.T) {
	channel := &pageSinkChannel{err: fmt.Errorf("retired: %w", io.ErrClosedPipe)}
	logs := new(pageSinkLogHandler)
	sink := NewPageSink(channel, "correlation", slog.New(logs))
	ev := seam.StreamEvent{Envelope: seam.Envelope{OperationID: "op-closed", TraceID: "trace-closed"}}
	if err := sink.Emit(ev); err != nil {
		t.Fatalf("Emit() error = %v, want nil", err)
	}
	records := logs.snapshot()
	if len(records) != 1 || records[0].Level != slog.LevelInfo || records[0].Message != "bridge.page_closed" {
		t.Fatalf("closed receipt = %#v, want one INFO bridge.page_closed", records)
	}
	attrs := pageSinkRecordAttrs(records[0])
	if attrs["decision"].String() != "page_closed" || attrs["cause"].String() != "io.ErrClosedPipe" || attrs["op_id"].String() != "op-closed" {
		t.Fatalf("closed receipt fields = %#v", attrs)
	}
}

func int64Ptr(value int64) *int64 { return &value }
