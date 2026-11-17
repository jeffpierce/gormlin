package diag

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStderrSinkWritesReadableRecord(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(NewStderrSink(&output))
	logger.Info("hello", "module", "message", "count", 3)

	line := output.String()
	for _, want := range []string{"time=", "level=INFO", "msg=hello", "module=message", "count=3"} {
		if !strings.Contains(line, want) {
			t.Fatalf("stderr line %q does not contain %q", line, want)
		}
	}
}

func TestFileSinkRotationCompressesAndIgnoresLegacyFileCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diag.jsonl")
	sink, err := NewFileSink(path, 128, 2)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(sink)
	for i := 0; i < 24; i++ {
		logger.Info("rotation", "index", i, "payload", strings.Repeat("x", 220))
	}
	if err := sink.Close(); err != nil {
		t.Fatal(err)
	}

	retention, err := InspectRetention(path, DefaultLogRetentionBudgetBytes, DefaultLogRetentionAge)
	if err != nil {
		t.Fatal(err)
	}
	if len(retention.Segments) <= 2 {
		t.Fatalf("legacy maxFiles truncated retained segments: got %d, want more than 2", len(retention.Segments))
	}
	paths := []string{path}
	for _, segment := range retention.Segments {
		if !segment.Compressed {
			t.Fatalf("retained segment %s is not compressed", segment.Path)
		}
		paths = append(paths, segment.Path)
	}
	for _, segmentPath := range paths {
		data, err := readLogSegment(segmentPath)
		if err != nil {
			t.Fatalf("read %s: %v", segmentPath, err)
		}
		if len(data) == 0 {
			t.Fatalf("rotation output %s is empty", segmentPath)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line == "" {
				continue
			}
			var record map[string]any
			if err := json.Unmarshal([]byte(line), &record); err != nil {
				t.Fatalf("invalid JSON in %s: %v", segmentPath, err)
			}
		}
	}
}

func readLogSegment(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if !strings.HasSuffix(path, ".gz") {
		return io.ReadAll(file)
	}
	reader, err := gzip.NewReader(file)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(reader)
}

func TestFileSinkCloseDrains(t *testing.T) {
	path := filepath.Join(t.TempDir(), "drain.jsonl")
	sink, err := NewFileSink(path, 1<<20, 1)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(sink)
	const records = 32
	for i := 0; i < records; i++ {
		logger.Info("drain", "index", i)
	}
	if err := sink.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// The writer's start receipt is the first line.
	if got := bytes.Count(data, []byte{'\n'}); got != records+1 {
		t.Fatalf("Close did not drain records: got %d lines, want the start receipt and %d", got, records)
	}
}

func TestFileSinkOverflowDropsWithoutBlocking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "overflow.jsonl")
	sink, err := NewFileSink(path, 1<<30, 1)
	if err != nil {
		t.Fatal(err)
	}

	release := make(chan struct{})
	blocked := &blockingHandler{entered: make(chan struct{}), release: release}
	sink.queue <- fileSinkEvent{
		handler: blocked,
		record:  slog.NewRecord(time.Now(), slog.LevelInfo, "blocking", 0),
	}
	select {
	case <-blocked.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("file sink consumer did not reach blocking control")
	}

	const extra = 16
	finished := make(chan struct{})
	start := time.Now()
	go func() {
		for i := 0; i < DefaultFileSinkQueueCapacity+extra; i++ {
			_ = sink.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "queued", uintptr(i)))
		}
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("producer stalled while the file sink queue was full")
	}
	if elapsed := time.Since(start); elapsed >= 2*time.Second {
		t.Fatalf("producer loop took too long: %s", elapsed)
	}
	got := sink.Dropped()
	if got != extra {
		t.Fatalf("Dropped()=%d, want %d", got, extra)
	}
	t.Logf("overflow: dropped=%d queue_capacity=%d producer_elapsed=%s", got, DefaultFileSinkQueueCapacity, time.Since(start))

	close(release)
	if err := sink.Close(); err == nil || !strings.Contains(err.Error(), "queue rejected") {
		t.Fatalf("Close must retain overflow evidence, got %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// The writer's start receipt, the accepted records, and the warning.
	if got := bytes.Count(data, []byte{'\n'}); got != DefaultFileSinkQueueCapacity+2 {
		t.Fatalf("Close output %d lines, want the start receipt, %d accepted records and the warning", got, DefaultFileSinkQueueCapacity)
	}
	if got := strings.Count(string(data), `"msg":"`+fileSinkOverflow+`"`); got != 1 {
		t.Fatalf("overflow warning count=%d, want 1", got)
	}
}

type blockingHandler struct {
	entered chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (h *blockingHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *blockingHandler) Handle(context.Context, slog.Record) error {
	h.once.Do(func() { close(h.entered) })
	<-h.release
	return nil
}

func (h *blockingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *blockingHandler) WithGroup(string) slog.Handler { return h }
