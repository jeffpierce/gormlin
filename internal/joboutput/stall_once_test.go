package joboutput

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type recordedLog struct {
	mu      sync.Mutex
	records []slog.Record
}

func (r *recordedLog) Enabled(context.Context, slog.Level) bool { return true }
func (r *recordedLog) Handle(_ context.Context, rec slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, rec.Clone())
	return nil
}
func (r *recordedLog) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r *recordedLog) WithGroup(string) slog.Handler      { return r }

func (r *recordedLog) named(msg string) []slog.Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []slog.Record
	for _, rec := range r.records {
		if rec.Message == msg {
			out = append(out, rec)
		}
	}
	return out
}

func attrInt(rec slog.Record, key string) int64 {
	var v int64 = -1
	rec.Attrs(func(a slog.Attr) bool {
		if a.Key == key {
			v = a.Value.Int64()
			return false
		}
		return true
	})
	return v
}

// Two pipes are already waiting on a full queue when the publisher stops.
// The stall is one cause: it pages once, and its recovery counts every byte
// both pipes lost.
func TestOneStallWithTwoWaitingPipesPagesOnceAndCountsEveryDroppedByte(t *testing.T) {
	logs := &recordedLog{}
	c := &capture{wake: make(chan struct{}, 1), lossReasons: map[string]bool{}, stallBound: 100 * time.Millisecond,
		store: &Store{log: slog.New(logs)}}
	c.room.L = &c.mu
	c.Offer(seam.JobStdout, make([]byte, seam.JobOutputQueueBytes)) // fills the queue exactly; nobody takes it
	var wg sync.WaitGroup
	for source, n := range map[seam.JobOutputSource]int{seam.JobStdout: 100, seam.JobStderr: 200} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.Offer(source, make([]byte, n))
		}()
	}
	wg.Wait()
	if errs := logs.named("job output publisher stalled"); len(errs) != 1 {
		t.Fatalf("one stall logged %d ERRORs", len(errs))
	}
	c.mu.Lock()
	if c.droppedBytes != 300 {
		c.mu.Unlock()
		t.Fatalf("dropped %d bytes, want 300", c.droppedBytes)
	}
	c.tookChunkLocked()
	c.mu.Unlock()
	recovered := logs.named("job output publisher recovered")
	if len(recovered) != 1 || attrInt(recovered[0], "dropped_bytes") != 300 {
		t.Fatalf("recovery receipt %d lines, dropped_bytes %v, want 1 line with 300", len(recovered), func() int64 {
			if len(recovered) == 0 {
				return -1
			}
			return attrInt(recovered[0], "dropped_bytes")
		}())
	}
}
