package conversation

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHistoricalScanSkipsOldGzipArchiveWithoutOpening(t *testing.T) {
	files, archivePath := writeBoundGzipArchive(t, "old-archive", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	files.root = files.archiveRoot()
	bound := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	var opens int
	oldOpen := transcriptScanOpenFile
	transcriptScanOpenFile = func(path string) (*os.File, error) {
		if path == archivePath+gzSuffix {
			opens++
		}
		return oldOpen(path)
	}
	t.Cleanup(func() { transcriptScanOpenFile = oldOpen })

	logs := captureLog(t)
	stats, err := files.scanTranscriptNewest(context.Background(), "old-archive", boundTestTranscriptID(t, "old-archive"), "teams:test", bound, func(transcriptFileLine, bool) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if opens != 0 || stats.bytes != 0 || stats.chunks != 0 || stats.stop != "archive_older_than_bound" {
		t.Fatalf("old archive opens=%d stats=%+v; want unopened bounded skip", opens, stats)
	}
	records := logs.records("conversation historical transcript archive skipped by time bound")
	if len(records) != 1 || records[0]["cause"] != "archive_modified_before_bound" || records[0]["effect"] != "gzip_archive_not_opened" {
		t.Fatalf("skip receipt = %v", records)
	}
	if filepath.Ext(archivePath) != ".jsonl" {
		t.Fatalf("archive path = %q", archivePath)
	}
}

func TestHistoricalScanReadsGzipArchiveAtOrAfterBound(t *testing.T) {
	files, archivePath := writeBoundGzipArchive(t, "new-archive", time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	info, err := os.Stat(archivePath + gzSuffix)
	if err != nil {
		t.Fatal(err)
	}
	bound := info.ModTime()
	var opens int
	oldOpen := transcriptScanOpenFile
	transcriptScanOpenFile = func(path string) (*os.File, error) {
		if path == archivePath+gzSuffix {
			opens++
		}
		return oldOpen(path)
	}
	t.Cleanup(func() { transcriptScanOpenFile = oldOpen })

	var lines int
	stats, err := files.scanTranscriptNewest(context.Background(), "new-archive", boundTestTranscriptID(t, "new-archive"), "teams:test", bound, func(transcriptFileLine, bool) bool { lines++; return true })
	if err != nil {
		t.Fatal(err)
	}
	if opens != 1 || lines != 1 || stats.stop != "eof" {
		t.Fatalf("new archive opens=%d lines=%d stats=%+v; want normal gzip scan", opens, lines, stats)
	}
}

func boundTestTranscriptID(t *testing.T, id string) string {
	t.Helper()
	transcript, err := TranscriptID(id)
	if err != nil {
		t.Fatal(err)
	}
	return transcript
}

func writeBoundGzipArchive(t *testing.T, id string, modTime time.Time) (*TranscriptFiles, string) {
	t.Helper()
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	archive, err := files.archivePath(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(archive), 0o700); err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(archive + gzSuffix)
	if err != nil {
		t.Fatal(err)
	}
	zipper := gzip.NewWriter(out)
	line, err := json.Marshal(transcriptFileLine{Version: transcriptFileVersion, EntryID: "entry", Kind: "fact", ConversationID: id, TranscriptID: boundTestTranscriptID(t, id), At: modTime, Fact: factRoot, Value: json.RawMessage(`"ok"`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zipper.Write(append(line, '\n')); err != nil {
		t.Fatal(err)
	}
	if err := zipper.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(archive+gzSuffix, modTime, modTime); err != nil {
		t.Fatal(err)
	}
	return files, archive
}
