package conversation

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

const sidecarFixtureID = "test-sidecar"

func sidecarFixture(t *testing.T) (*TranscriptFiles, string, func(string) []byte) {
	t.Helper()
	f := &TranscriptFiles{root: t.TempDir()}
	path, tid, err := f.path(sidecarFixtureID)
	if err != nil {
		t.Fatal(err)
	}
	return f, path, func(id string) []byte {
		raw, err := json.Marshal(transcriptFileLine{Version: transcriptFileVersion, EntryID: id, Kind: "fact",
			ConversationID: sidecarFixtureID, TranscriptID: tid, Fact: "fixture", Value: json.RawMessage("true")})
		if err != nil {
			t.Fatal(err)
		}
		return append(raw, '\n')
	}
}

func openSidecarTest(t *testing.T, f *TranscriptFiles, requirement transcriptIndexRequirement) (*transcriptSidecarPin, transcriptIndexReadReport) {
	t.Helper()
	pin, report, err := f.openTranscriptSidecar(t.Context(), sidecarFixtureID, transcriptIndexReadOptions{Requirement: requirement, Unsampled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return pin.(*transcriptSidecarPin), report
}

func appendSidecarTest(t *testing.T, path string, body []byte) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.Write(body)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		t.Fatal(err)
	}
}

func TestSidecarResumesManagedAppendAtTornLine(t *testing.T) {
	f, path, line := sidecarFixture(t)
	first, second := line("first"), line("second")
	initial := append(append([]byte{}, first...), second[:len(second)-1]...)
	if err := os.WriteFile(path, initial, 0600); err != nil {
		t.Fatal(err)
	}
	old, r := openSidecarTest(t, f, transcriptIndexTolerant)
	defer old.Close()
	if old.Metadata().Tail.Start != int64(len(first)) || r.LinesDecoded != 1 {
		t.Fatalf("snapshot=%+v report=%+v", old.Metadata(), r)
	}
	_, _, err := f.openTranscriptSidecar(t.Context(), sidecarFixtureID, transcriptIndexReadOptions{Requirement: transcriptIndexStrict}, nil)
	if err == nil || sidecarCause(err) != transcriptIndexTailIncomplete {
		t.Fatalf("strict error=%v", err)
	}
	if err := recordSidecarAppendIntent(old, []byte{'\n'}); err != nil {
		t.Fatal(err)
	}
	appendSidecarTest(t, path, []byte{'\n'})
	fresh, r := openSidecarTest(t, f, transcriptIndexStrict)
	defer fresh.Close()
	expected := sha256.Sum256(append(append([]byte{}, first...), second...))
	if r.SuffixBytes != int64(len(second)) || r.TranscriptBytesDecoded != int64(len(second)) ||
		r.LinesDecoded != 1 || fresh.Metadata().Binding.PrefixSHA256 != expected ||
		fresh.Metadata().Binding.Revision != old.Metadata().Binding.Revision+1 {
		t.Fatalf("unexpected recovery: snapshot=%+v report=%+v", fresh.Metadata(), r)
	}
	if _, found, _, err := old.Locate(t.Context(), "second"); err != nil || found {
		t.Fatalf("old cut saw new entry: %t %v", found, err)
	}
	loc, found, _, err := fresh.Locate(t.Context(), "second")
	if err != nil || !found {
		t.Fatalf("new cut cannot locate append: %t %v", found, err)
	}
	if _, _, err := old.ReadLine(t.Context(), loc); err == nil || sidecarCause(err) != transcriptIndexSnapshotChanged {
		t.Fatalf("old cut accepted a locator from the new cut: %v", err)
	}
	var got []int
	_, err = fresh.Iterate(t.Context(), transcriptIndexQuery{Posting: transcriptIndexByFact, Key: "fixture", AfterOrdinal: 1}, func(loc transcriptIndexLocator) (bool, error) {
		got = append(got, loc.Ordinal)
		return true, nil
	})
	if err != nil || fmt.Sprint(got) != "[2]" {
		t.Fatalf("posting cut=%v error=%v", got, err)
	}
}

func TestSidecarRejectsUnmanagedGrowthAndCachesCanonicalRefusal(t *testing.T) {
	f, path, line := sidecarFixture(t)
	if err := os.WriteFile(path, line("first"), 0600); err != nil {
		t.Fatal(err)
	}
	old, _ := openSidecarTest(t, f, transcriptIndexStrict)
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	appendSidecarTest(t, path, line("second"))
	fresh, r := openSidecarTest(t, f, transcriptIndexStrict)
	if err := fresh.Close(); err != nil {
		t.Fatal(err)
	}
	if r.SuffixBytes != 0 || r.LinesDecoded != 2 {
		t.Fatalf("unexplained growth used stale prefix: %+v", r)
	}
	appendSidecarTest(t, path, line("second"))
	for _, count := range []int64{3, 0} {
		pin, r, err := f.openTranscriptSidecar(t.Context(), sidecarFixtureID, transcriptIndexReadOptions{}, nil)
		if pin != nil || err == nil || sidecarCause(err) != transcriptIndexEvidenceUnreadable || r.LinesDecoded != count {
			t.Fatalf("duplicate refusal after %d lines: pin=%v report=%+v error=%v", count, pin, r, err)
		}
	}
}

func TestSidecarArchiveBackingReusedAndRecreated(t *testing.T) {
	f, path, line := sidecarFixture(t)
	raw := line("first")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	hot, _ := openSidecarTest(t, f, transcriptIndexStrict)
	if err := hot.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.moveToArchive(sidecarFixtureID); err != nil {
		t.Fatal(err)
	}
	archive, err := f.archiveView()
	if err != nil {
		t.Fatal(err)
	}
	pin, r := openSidecarTest(t, archive, transcriptIndexStrict)
	if r.LinesDecoded != 0 || r.CompressedBytesRead != 0 || pin.Metadata().Binding.PrefixSHA256 != sha256.Sum256(raw) {
		t.Fatalf("archive failed to reuse the verified prefix: %+v", r)
	}
	archivePath, _, err := archive.path(sidecarFixtureID)
	if err != nil {
		t.Fatal(err)
	}
	backing := sidecarSibling(archivePath, pin.manifest.Data, ".backing")
	if err := pin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(backing); err != nil {
		t.Fatal(err)
	}
	pin, r = openSidecarTest(t, archive, transcriptIndexStrict)
	if r.CompressedBytesRead == 0 || r.ExpandedBytes != int64(len(raw)) || r.LinesDecoded != 1 {
		t.Fatalf("rebuild did not recreate the missing backing in one pass: %+v", r)
	}
	loc, found, _, err := pin.Locate(t.Context(), "first")
	if err != nil || !found {
		t.Fatalf("archived locator: %t %v", found, err)
	}
	if err := f.moveFromArchive(sidecarFixtureID); err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	if _, _, err := pin.ReadLine(t.Context(), loc); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(transcriptSidecarPath(archivePath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retired archive sidecar still exists: %v", err)
	}
	restored, err := os.ReadFile(filepath.Clean(path))
	if err != nil || string(restored) != string(raw) {
		t.Fatalf("restored canonical bytes differ: %v", err)
	}
}

func TestSidecarDistinguishesOptionalPageAndMissingSection(t *testing.T) {
	f, path, line := sidecarFixture(t)
	if err := os.WriteFile(path, line("first"), 0600); err != nil {
		t.Fatal(err)
	}
	folds := func(transcriptIndexPin) (transcriptIndexApplier, func() (transcriptSidecarFoldChanges, error), error) {
		return nil, func() (transcriptSidecarFoldChanges, error) {
			return transcriptSidecarFoldChanges{Pages: []transcriptSidecarSectionPage{
				{Section: transcriptIndexCommittedSection, Version: 1, Data: []byte("{}")},
			}}, nil
		}, nil
	}
	ctx := t.Context()
	pin, _, err := f.openTranscriptSidecar(ctx, sidecarFixtureID, transcriptIndexReadOptions{Requirement: transcriptIndexStrict}, folds)
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	if raw, _, err := pin.ReadSectionPage(ctx, transcriptIndexCommittedSection, "op/absent"); raw != nil || err != nil {
		t.Fatalf("optional committed page: raw=%q err=%v", raw, err)
	}
	if raw, _, err := pin.ReadSectionPage(ctx, transcriptIndexCommittedSection, ""); string(raw) != "{}" || err != nil {
		t.Fatalf("committed root: raw=%q err=%v", raw, err)
	}
	if _, _, err := pin.ReadSectionPage(ctx, transcriptIndexInboxSection, "item/absent"); err == nil || sidecarCause(err) != transcriptIndexUnavailable {
		t.Fatalf("unpublished inbox section returned %v", err)
	}
}
