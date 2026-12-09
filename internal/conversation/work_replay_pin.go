package conversation

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// workReplayPin fixes the length and identity of every retained transcript in
// one home, each at its own moment inside the pin's window (pinWorkReplayHome,
// work_replay_pin_build.go). Reads made under it stop at those lengths.
// Transcript bytes change only under the writer lock. A transcript that ends in
// a complete line only grows, by whole appended lines, so a line appended after
// the instant lies past its pinned length and cannot change what the reads
// conclude. A transcript that ends in an incomplete line (a write cut off by a
// crash) is cut back to its last complete line by the next append, which then
// writes inside the pinned length; a read of it fails, as an unpinned read of
// the torn line does. Every other change to a pinned transcript (another
// identity, a move between the active and archived homes, a shorter file)
// fails the read too. An uncertain write is not one: a write whose Sync failed
// is in the file, and one that failed is cut back out of it
// (transcript_append_write.go). A transcript created after
// the instant is empty in the view, and one that left its pinned place is
// never skipped.
type workReplayPin struct {
	files  *TranscriptFiles
	byID   map[string]pinnedTranscript
	byPath map[string]bool
	inDir  map[string]int
}

type pinnedTranscript struct {
	path string
	info os.FileInfo
	torn bool
}

// pinAfterHomeListing is set only by tests, to move a transcript between the
// listing of one home and the next.
var pinAfterHomeListing func(dir string)

type workReplayHomeEntry struct {
	id, path, dir string
}

// listWorkReplayHomes names the retained transcripts of the active home and
// of the archive, in directory order.
func listWorkReplayHomes(files *TranscriptFiles) ([]workReplayHomeEntry, error) {
	var out []workReplayHomeEntry
	for i, dir := range transcriptHomes(files.root) { // active, flat archive, each archive month
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) && i > 0 {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("work replay: pin transcript home: %w", err)
		}
		if pinAfterHomeListing != nil {
			pinAfterHomeListing(dir)
		}
		for _, entry := range entries {
			id, keep, err := retainedTranscriptName(entry, dir)
			if err != nil {
				return nil, err
			}
			if keep {
				out = append(out, workReplayHomeEntry{id: string(id), path: filepath.Join(dir, entry.Name()), dir: dir})
			}
		}
	}
	return out, nil
}

// transcriptIdentity reads the file's identity through an open handle, so it
// names the file at this instant rather than whatever later holds the path,
// and whether its last line is incomplete.
func transcriptIdentity(path string) (os.FileInfo, bool, error) {
	if isGzipPath(path) {
		// An archived transcript is never appended to, so it has no torn tail and its identity is the
		// compressed file's; reading it needs no open here.
		info, err := os.Stat(path)
		if err == nil && !info.Mode().IsRegular() {
			err = fmt.Errorf("work replay: invalid transcript file")
		}
		return info, false, err
	}
	workReplayOpens.Add(1)
	file, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	info, err := file.Stat()
	torn := false
	if err == nil && info.Mode().IsRegular() && info.Size() > 0 {
		var last [1]byte
		if _, err = file.ReadAt(last[:], info.Size()-1); err == nil {
			torn = last[0] != '\n'
		}
	}
	err = errors.Join(err, file.Close())
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, fmt.Errorf("work replay: invalid transcript file")
	}
	return info, torn, nil
}

// retainedTranscriptName is the one rule for which directory entries are
// retained transcripts: a gen- name that is not a well-formed transcript is an
// error, never a skipped file.
func retainedTranscriptName(entry os.DirEntry, dir string) (seam.OpaqueID, bool, error) {
	name := entry.Name()
	if !strings.HasPrefix(name, "gen-") || entry.Type().IsRegular() && isTranscriptSidecarFile(name) {
		return "", false, nil
	}
	if plainName := strings.TrimSuffix(name, gzSuffix); plainName != name && strings.HasSuffix(plainName, ".jsonl") {
		// A compressed archived transcript is retained like a plain one, unless it is the leftover
		// duplicate of one that is active or plain (transcript_gzip.go).
		if shadowedArchiveCopy(dir, plainName) {
			return "", false, nil
		}
		name = plainName
	} else if shadowedMonthlyArchive(dir, name) {
		return "", false, nil
	}
	if !strings.HasSuffix(name, ".jsonl") {
		return "", false, fmt.Errorf("work replay: unrecognized transcript filename in %s", filepath.Base(dir))
	}
	info, infoErr := entry.Info()
	if errors.Is(infoErr, os.ErrNotExist) && isArchiveRoot(archiveRootOf(dir)) {
		return "", false, nil
	}
	if infoErr != nil || !info.Mode().IsRegular() {
		return "", false, fmt.Errorf("work replay: invalid transcript file in %s: %v", filepath.Base(dir), infoErr)
	}
	encoded := strings.TrimSuffix(strings.TrimPrefix(name, "gen-"), ".jsonl")
	raw, decodeErr := hex.DecodeString(encoded)
	if decodeErr != nil || len(raw) == 0 || hex.EncodeToString(raw) != encoded || !boundedIdentity(string(raw), 512) {
		return "", false, fmt.Errorf("work replay: unreadable transcript identity in %s", filepath.Base(dir))
	}
	return seam.OpaqueID(raw), true, nil
}

// keeps reports whether later, a pin made after p, holds the same transcript
// of conversation that p does: the same file in the same place, no shorter,
// Lines appended between the two instants are allowed; a move, replacement or
// shortening is a change.
func (p *workReplayPin) keeps(later *workReplayPin, conversation string) bool {
	if p == nil || later == nil {
		return false
	}
	before, pinned := p.byID[conversation]
	after, still := later.byID[conversation]
	return pinned && still && after.path == before.path && os.SameFile(before.info, after.info) &&
		after.info.Size() >= before.info.Size()
}

// open is openWorkReplaySnapshot under the pin: the returned FileInfo is the
// pinned one, so every read stops at the pinned length.
func (p *workReplayPin) open(files *TranscriptFiles, conversation string) (*os.File, string, string, os.FileInfo, error) {
	entry, pinned := p.byID[conversation]
	if !pinned {
		return nil, "", "", nil, fmt.Errorf("work replay: transcript placement is missing or ambiguous")
	}
	if entry.torn {
		return nil, "", "", nil, fmt.Errorf("work replay: transcript ends in an incomplete line")
	}
	unlock := files.lockConv(conversation, "work_replay_pin_open")
	path, id, err := workReplayPlacement(files, conversation)
	if err == nil && path != entry.path {
		err = fmt.Errorf("work replay: transcript placement changed")
	}
	var file *os.File
	if err == nil {
		workReplayOpens.Add(1)
		file, err = openReplayFile(path)
	}
	unlock()
	if err != nil {
		return nil, "", "", nil, err
	}
	err = func() error {
		defer files.lockConv(conversation, "work_replay_pin_verify")()
		return verifyWorkReplaySnapshotLocked(files, conversation, path, file, entry.info)
	}()
	if err != nil {
		_ = file.Close()
		return nil, "", "", nil, err
	}
	if isGzipPath(path) {
		// The pinned identity is the compressed file's; the reader's length is that of the expanded copy,
		// which is the whole transcript because an archived one is never appended to.
		info, statErr := file.Stat()
		if statErr != nil {
			_ = file.Close()
			return nil, "", "", nil, statErr
		}
		return file, path, id, info, nil
	}
	return file, path, id, entry.info, nil
}
