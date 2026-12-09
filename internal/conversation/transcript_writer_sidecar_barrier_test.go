package conversation

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
)

func TestWriterAppendRacingAcquisitionBarrierReturnsSnapshotChangedThenCatchesUp(t *testing.T) {
	quiet := transcriptSidecarIntentQuietWindow
	transcriptSidecarIntentQuietWindow = time.Hour
	defer func() { transcriptSidecarIntentQuietWindow = quiet }()

	f, path, line := sidecarFixture(t)
	if err := os.WriteFile(path, line("seed"), 0600); err != nil {
		t.Fatal(err)
	}
	base, _ := openSidecarTest(t, f, transcriptIndexTolerant)
	cut := base.Metadata().CapturedEOF
	if err := base.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.AppendFact(context.Background(), sidecarFixtureID, "before-capture", true); err != nil {
		t.Fatal(err)
	}

	// File capture is outside the conversation lock. A concurrent append before
	// the in-memory snapshot must be rejected instead of silently rebuilding.
	file, source, err := openSidecarSource(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var manifest transcriptSidecarManifest
	var readReport transcriptIndexReadReport
	if err := readSidecarRecord(transcriptSidecarPath(path), &manifest, &readReport); err != nil {
		t.Fatal(err)
	}
	if err := f.AppendFact(context.Background(), sidecarFixtureID, "between-capture-and-snapshot", true); err != nil {
		t.Fatal(err)
	}
	unlock := f.sidecarStateLock(sidecarFixtureID, "test_acquisition_snapshot", &readReport)
	intent, err := f.snapshotWriterAppendIntentLocked(sidecarFixtureID, source, &manifest, nil)
	unlock()
	if err == nil || sidecarCause(err) != transcriptIndexSnapshotChanged || intent != nil {
		t.Fatalf("snapshot accepted a stale source: intent=%+v err=%v", intent, err)
	}

	previousLogger := slog.Default()
	var logs bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })
	current, report, err := f.openTranscriptSidecar(context.Background(), sidecarFixtureID,
		transcriptIndexReadOptions{Requirement: transcriptIndexTolerant, Unsampled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	canonical, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if report.LinesDecoded != 2 || report.SuffixBytes != int64(len(canonical)-int(cut)) ||
		report.TranscriptBytesDecoded != report.SuffixBytes {
		t.Fatalf("fresh acquisition did not catch up only the two appended lines: %+v", report)
	}
	if strings.Contains(logs.String(), transcriptSidecarRebuildMessage) {
		t.Fatalf("racing acquisition rebuilt instead of catching up: %s", logs.String())
	}
	for _, field := range []string{"conversation transcript sidecar append intent", "conversation_id=test-sidecar",
		"trigger=acquire", "cut_eof=", "intent_size=", "elapsed_us="} {
		if !strings.Contains(logs.String(), field) {
			t.Fatalf("acquisition snapshot log omitted %q: %s", field, logs.String())
		}
	}
}
