package conversation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWriterSidecarCumulativeCatchUpAndRestart(t *testing.T) {
	f, path, line := sidecarFixture(t)
	if err := os.WriteFile(path, line("seed"), 0600); err != nil {
		t.Fatal(err)
	}
	pin, _ := openSidecarTest(t, f, transcriptIndexTolerant)
	cut := pin.Metadata().CapturedEOF
	if value, ok := f.writerSidecars.Load(sidecarFixtureID); !ok || value.(*transcriptWriterSidecarState).manifest.Snapshot.Binding.Identity.Representation != "plain" {
		state, _ := value.(*transcriptWriterSidecarState)
		t.Fatalf("writer state not reset at cut: ok=%t active=%t repr=%q cut=%d", ok, state.active, state.manifest.Snapshot.Binding.Identity.Representation, state.manifest.SourceSize)
	}
	if err := pin.Close(); err != nil {
		t.Fatal(err)
	}
	var expected []byte
	var expectedFacts []string
	appendAndTrack := func(files *TranscriptFiles, fact string) {
		t.Helper()
		before, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := files.AppendFact(context.Background(), sidecarFixtureID, fact, true); err != nil {
			t.Fatal(err)
		}
		canonical, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		expected = append(expected, canonical[before.Size():]...)
		expectedFacts = append(expectedFacts, fact)
	}
	for i := range 4 {
		name := "append-" + string(rune('a'+i))
		appendAndTrack(f, name)
	}
	flushWriterTestIntent(t, f, "shutdown")
	pathRoot := filepath.Dir(path)
	restarted, err := NewTranscriptFiles(pathRoot)
	if err != nil {
		t.Fatal(err)
	}
	for i := 4; i < 7; i++ {
		name := "append-" + string(rune('a'+i))
		appendAndTrack(restarted, name)
	}
	canonical, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(canonical[cut:], expected) {
		t.Fatalf("tracked append bytes differ from canonical suffix: suffix=%d tracked=%d", len(canonical[cut:]), len(expected))
	}
	published, report, err := restarted.openTranscriptSidecar(context.Background(), sidecarFixtureID,
		transcriptIndexReadOptions{Requirement: transcriptIndexTolerant, Unsampled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer published.Close()
	if report.SuffixBytes != int64(len(expected)) || report.TranscriptBytesDecoded != int64(len(expected)) || report.LinesDecoded != 7 {
		t.Fatalf("catch-up did not read only the append suffix: got %+v suffix=%d", report, len(expected))
	}
	if published.Metadata().Binding.PrefixBytes != int64(len(canonical)) || published.Metadata().Binding.PrefixSHA256 != sha256.Sum256(canonical) {
		t.Fatalf("published cut does not cover canonical bytes: %+v", published.Metadata())
	}
	var got []string
	_, err = published.Iterate(context.Background(), transcriptIndexQuery{Posting: transcriptIndexAll}, func(loc transcriptIndexLocator) (bool, error) {
		line, _, err := published.ReadLine(context.Background(), loc)
		if err == nil && line.Fact != "fixture" {
			got = append(got, line.Fact)
		}
		return true, err
	})
	if err != nil || len(got) != len(expectedFacts) {
		t.Fatalf("catch-up did not index all appended lines: got=%v err=%v", got, err)
	}
	for i := range expectedFacts {
		if got[i] != expectedFacts[i] {
			t.Fatalf("catch-up decoded line %d as %q, want %q", i, got[i], expectedFacts[i])
		}
	}
}

func TestWriterAppendRacingCatchUpDoesNotPublishStaleBase(t *testing.T) {
	f, path, line := sidecarFixture(t)
	if err := os.WriteFile(path, line("seed"), 0600); err != nil {
		t.Fatal(err)
	}
	base, _ := openSidecarTest(t, f, transcriptIndexTolerant)
	_ = base.Close()
	if err := f.AppendFact(context.Background(), sidecarFixtureID, "first", true); err != nil {
		t.Fatal(err)
	}
	flushWriterTestIntent(t, f, "idle")
	file, source, err := openSidecarSource(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var manifest transcriptSidecarManifest
	var report transcriptIndexReadReport
	if err := readSidecarRecord(transcriptSidecarPath(path), &manifest, &report); err != nil {
		t.Fatal(err)
	}
	verify := func(publish func() error) error {
		if err := f.AppendFact(context.Background(), sidecarFixtureID, "racing", true); err != nil {
			return err
		}
		current, now, err := openSidecarSource(path)
		if err == nil {
			err = current.Close()
		}
		if err != nil || now != source {
			return sidecarFailure(transcriptIndexSnapshotChanged, err)
		}
		return publish()
	}
	_, err = recoverTranscriptSidecar(context.Background(), file, source, manifest, nil, verify, &report)
	if err == nil || sidecarCause(err) != transcriptIndexSnapshotChanged {
		t.Fatalf("catch-up publish accepted a concurrent append: %v", err)
	}
	current, currentReport, err := f.openTranscriptSidecar(context.Background(), sidecarFixtureID,
		transcriptIndexReadOptions{Requirement: transcriptIndexTolerant, Unsampled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	if currentReport.SuffixBytes == 0 || currentReport.LinesDecoded != 2 {
		t.Fatalf("writer base was corrupted after raced publication: %+v", currentReport)
	}
}

func TestWriterAppendDuringIntentFlushKeepsCumulativeBase(t *testing.T) {
	quiet := transcriptSidecarIntentQuietWindow
	transcriptSidecarIntentQuietWindow = time.Hour
	defer func() { transcriptSidecarIntentQuietWindow = quiet }()
	f, path, line := sidecarFixture(t)
	if err := os.WriteFile(path, line("seed"), 0600); err != nil {
		t.Fatal(err)
	}
	base, _ := openSidecarTest(t, f, transcriptIndexTolerant)
	_ = base.Close()
	if err := f.AppendFact(context.Background(), sidecarFixtureID, "before-flush", true); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	flushDone := make(chan error, 1)
	appendDone := make(chan error, 1)
	go func() { <-start; flushDone <- f.flushPendingWriterIntents(context.Background()) }()
	go func() {
		<-start
		appendDone <- f.AppendFact(context.Background(), sidecarFixtureID, "during-flush", true)
	}()
	close(start)
	if err := <-flushDone; err != nil {
		t.Fatal(err)
	}
	if err := <-appendDone; err != nil {
		t.Fatal(err)
	}
	current, report, err := f.openTranscriptSidecar(context.Background(), sidecarFixtureID,
		transcriptIndexReadOptions{Requirement: transcriptIndexTolerant, Unsampled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	if report.LinesDecoded != 2 || report.SuffixBytes == 0 {
		t.Fatalf("concurrent flush lost or overclaimed the writer suffix: %+v", report)
	}
}

func TestWriterSidecarCrashBeforeIdleFlushRebuildsOnce(t *testing.T) {
	quiet := transcriptSidecarIntentQuietWindow
	transcriptSidecarIntentQuietWindow = time.Hour
	defer func() { transcriptSidecarIntentQuietWindow = quiet }()
	f, path, line := sidecarFixture(t)
	if err := os.WriteFile(path, line("seed"), 0600); err != nil {
		t.Fatal(err)
	}
	pin, _ := openSidecarTest(t, f, transcriptIndexTolerant)
	_ = pin.Close()
	for _, name := range []string{"before-crash-a", "before-crash-b"} {
		if err := f.AppendFact(context.Background(), sidecarFixtureID, name, true); err != nil {
			t.Fatal(err)
		}
	}
	value, ok := f.writerSidecars.Load(sidecarFixtureID)
	if !ok || value.(*transcriptWriterSidecarState).timer == nil || !value.(*transcriptWriterSidecarState).timer.Stop() {
		t.Fatal("could not stop the idle flush to simulate a crash")
	}
	if _, err := os.Stat(sidecarIntentPath(path)); !os.IsNotExist(err) {
		t.Fatalf("append wrote intent before the delayed flush: %v", err)
	}
	restarted, err := NewTranscriptFiles(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	previousLogger := slog.Default()
	var logs bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })
	rebuilt, report, err := restarted.openTranscriptSidecar(context.Background(), sidecarFixtureID,
		transcriptIndexReadOptions{Requirement: transcriptIndexTolerant, Unsampled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rebuilt.Close()
	if report.LinesDecoded != 3 || report.TranscriptBytesDecoded == 0 {
		t.Fatalf("unflushed appends did not trigger one rebuild: %+v", report)
	}
	second, report, err := restarted.openTranscriptSidecar(context.Background(), sidecarFixtureID,
		transcriptIndexReadOptions{Requirement: transcriptIndexTolerant, Unsampled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if report.LinesDecoded != 0 || report.TranscriptBytesDecoded != 0 {
		t.Fatalf("rebuild refusal repeated instead of hitting the new cut: %+v", report)
	}
	if got := strings.Count(logs.String(), transcriptSidecarRebuildMessage); got != 1 {
		t.Fatalf("got %d logged rebuilds, want one: %s", got, logs.String())
	}
}

func TestWriterSidecarShortWriteKeepsThePriorCut(t *testing.T) {
	f, path, line := sidecarFixture(t)
	initial := line("seed")
	if err := os.WriteFile(path, initial, 0600); err != nil {
		t.Fatal(err)
	}
	base, _ := openSidecarTest(t, f, transcriptIndexTolerant)
	_ = base.Close()

	previousWrite := transcriptFileWrite
	transcriptFileWrite = func(file *os.File, body []byte) (int, error) {
		return file.Write(body[:len(body)/2])
	}
	defer func() { transcriptFileWrite = previousWrite }()
	if err := f.AppendFact(context.Background(), sidecarFixtureID, "short", true); err == nil {
		t.Fatal("short write returned success")
	}
	canonical, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(canonical, initial) {
		t.Fatalf("failed append left bytes outside the prior cut: got=%d want=%d", len(canonical), len(initial))
	}
	if _, err := os.Stat(sidecarIntentPath(path)); !os.IsNotExist(err) {
		t.Fatalf("short write produced a sidecar intent: %v", err)
	}
	previousLogger := slog.Default()
	var logs bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })
	current, report, err := f.openTranscriptSidecar(context.Background(), sidecarFixtureID,
		transcriptIndexReadOptions{Requirement: transcriptIndexTolerant, Unsampled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := current.Close(); err != nil {
		t.Fatal(err)
	}
	if report.LinesDecoded != 1 || report.TranscriptBytesDecoded == 0 {
		t.Fatalf("stale stamp did not cause the expected one-time rebuild: %+v", report)
	}
	current, report, err = f.openTranscriptSidecar(context.Background(), sidecarFixtureID,
		transcriptIndexReadOptions{Requirement: transcriptIndexTolerant, Unsampled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	if report.LinesDecoded != 0 || report.TranscriptBytesDecoded != 0 {
		t.Fatalf("rebuild repeated instead of hitting the new cut: %+v", report)
	}
	if got := strings.Count(logs.String(), transcriptSidecarRebuildMessage); got != 1 {
		t.Fatalf("got %d logged rebuilds, want one: %s", got, logs.String())
	}
}
