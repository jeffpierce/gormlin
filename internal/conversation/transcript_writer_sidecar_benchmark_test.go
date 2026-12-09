package conversation

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

func BenchmarkTranscriptAppend(b *testing.B) {
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer slog.SetDefault(previous)
	for _, withSidecar := range []bool{false, true} {
		name := "without-sidecar"
		if withSidecar {
			name = "with-sidecar"
		}
		b.Run(name, func(b *testing.B) {
			quiet := transcriptSidecarIntentQuietWindow
			if withSidecar {
				transcriptSidecarIntentQuietWindow = time.Hour
				defer func() { transcriptSidecarIntentQuietWindow = quiet }()
			}
			f, err := NewTranscriptFiles(b.TempDir())
			if err != nil {
				b.Fatal(err)
			}
			if err := f.AppendFact(context.Background(), sidecarFixtureID, "seed", true); err != nil {
				b.Fatal(err)
			}
			if withSidecar {
				pin, _, err := f.openTranscriptSidecar(context.Background(), sidecarFixtureID,
					transcriptIndexReadOptions{Requirement: transcriptIndexTolerant}, nil)
				if err != nil {
					b.Fatal(err)
				}
				_ = pin.Close()
			}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := f.AppendFact(context.Background(), sidecarFixtureID, "bench", i); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkTranscriptAppendThenAcquire(b *testing.B) {
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer slog.SetDefault(previous)
	quiet := transcriptSidecarIntentQuietWindow
	transcriptSidecarIntentQuietWindow = time.Hour
	defer func() { transcriptSidecarIntentQuietWindow = quiet }()
	f, err := NewTranscriptFiles(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	if err := f.AppendFact(context.Background(), sidecarFixtureID, "seed", true); err != nil {
		b.Fatal(err)
	}
	base, _, err := f.openTranscriptSidecar(context.Background(), sidecarFixtureID,
		transcriptIndexReadOptions{Requirement: transcriptIndexTolerant}, nil)
	if err != nil {
		b.Fatal(err)
	}
	if err := base.Close(); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := f.AppendFact(context.Background(), sidecarFixtureID, "dispatch", i); err != nil {
			b.Fatal(err)
		}
		pin, _, err := f.openTranscriptSidecar(context.Background(), sidecarFixtureID,
			transcriptIndexReadOptions{Requirement: transcriptIndexTolerant}, nil)
		if err != nil {
			b.Fatal(err)
		}
		if err := pin.Close(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTranscriptSidecarIntentFlush(b *testing.B) {
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer slog.SetDefault(previous)
	quiet := transcriptSidecarIntentQuietWindow
	transcriptSidecarIntentQuietWindow = time.Hour
	defer func() { transcriptSidecarIntentQuietWindow = quiet }()
	f, err := NewTranscriptFiles(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	if err := f.AppendFact(context.Background(), sidecarFixtureID, "seed", true); err != nil {
		b.Fatal(err)
	}
	pin, _, err := f.openTranscriptSidecar(context.Background(), sidecarFixtureID,
		transcriptIndexReadOptions{Requirement: transcriptIndexTolerant}, nil)
	if err != nil {
		b.Fatal(err)
	}
	_ = pin.Close()
	var flushTime time.Duration
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := range 100 {
			if err := f.AppendFact(context.Background(), sidecarFixtureID, "flush-bench", i*100+j); err != nil {
				b.Fatal(err)
			}
		}
		b.StopTimer()
		start := time.Now()
		flushWriterTestIntent(b, f, "idle")
		flushTime += time.Since(start)
		b.StartTimer()
	}
	b.ReportMetric(float64(flushTime.Microseconds())/float64(b.N), "us/flush")
	b.ReportMetric(1, "flushes/100appends")
}

func flushWriterTestIntent(tb testing.TB, f *TranscriptFiles, trigger string) {
	tb.Helper()
	if trigger == "shutdown" {
		if err := f.flushPendingWriterIntents(context.Background()); err != nil {
			tb.Fatal(err)
		}
		return
	}
	unlock := f.lockConv(sidecarFixtureID, "test_intent_flush")
	defer unlock()
	value, ok := f.writerSidecars.Load(sidecarFixtureID)
	if !ok {
		tb.Fatal("writer sidecar state is missing")
	}
	path, _, err := f.path(sidecarFixtureID)
	err = errors.Join(err, f.flushWriterIntentLocked(sidecarFixtureID, path, value.(*transcriptWriterSidecarState), trigger, 0))
	if err != nil {
		tb.Fatal(err)
	}
}
