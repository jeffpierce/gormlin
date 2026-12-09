package conversation

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCommittedIndexCancellationLogsCancelledWithoutWarning(t *testing.T) {
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(previous)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = (&Store{transcriptFiles: files}).LoadTranscript(ctx, seam.OpaqueID("cancelled-read"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("read error = %v, want context.Canceled", err)
	}
	line := output.String()
	if !strings.Contains(line, "outcome=cancelled") || !strings.Contains(line, "cause=cancelled") {
		t.Fatalf("cancellation receipt = %q, want cancelled outcome and cause", line)
	}
	if strings.Contains(line, "level=WARN") {
		t.Fatalf("cancellation was logged at WARN: %q", line)
	}
}
