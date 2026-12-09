package conversation

import (
	"bytes"
	"crypto/sha256"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func TestArchiveProofIsSkippedWithoutAValidManifest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.jsonl")
	var sum [sha256.Size]byte
	if got := archiveProofFor(path, &sum); got != nil {
		t.Fatal("missing manifest requested a full transcript proof")
	}
	if err := os.WriteFile(transcriptSidecarPath(path), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := archiveProofFor(path, &sum); got != nil {
		t.Fatal("invalid manifest requested a full transcript proof")
	}
	f, validPath, line := sidecarFixture(t)
	if err := os.WriteFile(validPath, line("valid"), 0600); err != nil {
		t.Fatal(err)
	}
	pin, _ := openSidecarTest(t, f, transcriptIndexStrict)
	if err := pin.Close(); err != nil {
		t.Fatal(err)
	}
	if got := archiveProofFor(validPath, &sum); got != &sum {
		t.Fatal("valid plain sidecar did not request the archive proof")
	}
}

func TestArchiveDeclineLogsOnlyForExistingSidecar(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	path := filepath.Join(t.TempDir(), "chat.jsonl")
	prepareArchivedSidecar(path, path+gzSuffix, [sha256.Size]byte{})(false)
	if logs.Len() != 0 {
		t.Fatalf("missing sidecar emitted a decline: %s", logs.String())
	}
	if err := os.WriteFile(transcriptSidecarPath(path), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	prepareArchivedSidecar(path, path+gzSuffix, [sha256.Size]byte{})(false)
	if got := logs.String(); !strings.Contains(got, "conversation transcript sidecar archive retarget declined") || !strings.Contains(got, "reason=manifest_unreadable") {
		t.Fatalf("existing invalid sidecar decline not logged with cause: %s", got)
	}
}

func TestSidecarRetargetWarnClassifiesCrossVolume(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	errno := syscall.Errno(18)
	if runtime.GOOS == "windows" {
		errno = 17 // ERROR_NOT_SAME_DEVICE
	}
	logSidecarRetarget("archive/chat.jsonl", errno)
	if got := logs.String(); !strings.Contains(got, "cause=cross_volume") {
		t.Fatalf("cross-volume retarget cause missing: %s", got)
	}
}

func TestArchiveDeclineReasonCodes(t *testing.T) {
	for _, reason := range []string{"invalid", "digest_mismatch", "tail_uncertain", "not_plain", "source_changed", "no_data", "manifest_unreadable"} {
		t.Run(reason, func(t *testing.T) {
			f, path, line := sidecarFixture(t)
			if err := os.WriteFile(path, line("valid"), 0600); err != nil {
				t.Fatal(err)
			}
			pin, _ := openSidecarTest(t, f, transcriptIndexStrict)
			m := pin.manifest
			if err := pin.Close(); err != nil {
				t.Fatal(err)
			}
			switch reason {
			case "invalid":
				m.Snapshot.SidecarVersion++
			case "tail_uncertain":
				prefix := m.Snapshot.Binding.PrefixBytes
				m.Snapshot.CapturedEOF = prefix + 1
				m.Snapshot.Tail = transcriptIndexTail{Start: prefix, ObservedEOF: prefix + 1, Cause: transcriptIndexTailIncomplete}
			case "not_plain":
				m.Snapshot.Binding.Identity.Representation = "gzip"
			case "source_changed":
				if err := os.WriteFile(path, append(line("valid"), 'x'), 0600); err != nil {
					t.Fatal(err)
				}
			case "no_data":
				if err := os.Remove(sidecarSibling(path, m.Data, "")); err != nil {
					t.Fatal(err)
				}
			case "manifest_unreadable":
				if err := os.WriteFile(transcriptSidecarPath(path), []byte("invalid"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if reason != "manifest_unreadable" {
				tmp, err := stageSidecarRecord(transcriptSidecarPath(path), m)
				if err != nil {
					t.Fatal(err)
				}
				if err := replaceTranscriptSidecar(tmp, transcriptSidecarPath(path)); err != nil {
					t.Fatal(err)
				}
			}
			var logs bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(old) })
			prepareArchivedSidecar(path, path+gzSuffix, [sha256.Size]byte{})(false)
			got := logs.String()
			if !strings.Contains(got, "reason="+reason) || strings.Count(got, "conversation transcript sidecar archive retarget declined") != 1 {
				t.Fatalf("decline reason %q was not logged exactly once: %s", reason, got)
			}
			switch reason {
			case "manifest_unreadable", "invalid", "tail_uncertain", "no_data":
				if !strings.Contains(got, "error=") {
					t.Fatalf("decline %q dropped the error behind it: %s", reason, got)
				}
			}
		})
	}
}

func TestRetireTranscriptSidecarRemovesOnlyItsGenerationFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "chat.jsonl")
	owned := []string{
		transcriptSidecarPath(path), sidecarIntentPath(path),
		filepath.Join(dir, "chat.jsonl.idx.gen1.pages"),
		filepath.Join(dir, "chat.jsonl.idx.gen1.pages.backing"),
		filepath.Join(dir, ".chat.jsonl.idx.staged.tmp"),
	}
	for _, name := range append(append([]string{}, owned...), filepath.Join(dir, "other.jsonl.idx.gen1.pages")) {
		if err := os.WriteFile(name, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	retireTranscriptSidecar(path)
	for _, name := range owned {
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			t.Errorf("sidecar leftover remains at %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "other.jsonl.idx.gen1.pages")); err != nil {
		t.Fatalf("retirement touched another transcript: %v", err)
	}
}
