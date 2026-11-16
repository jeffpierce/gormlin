package conversation

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// workReplayPin fixes, at one instant, the length and identity of every
// retained transcript in one home. Reads made under it stop at those lengths,
// so together they observe the home exactly as it stood at that instant.
// Transcript bytes change only under the writer lock. A transcript that ends in
// a complete line only grows, by whole appended lines, so a line appended after
// the instant lies past its pinned length and cannot change what the reads
// conclude. A transcript that ends in an incomplete line (a write cut off by a
// crash) is cut back to its last complete line by the next append, which then
// writes inside the pinned length; a read of it fails, as an unpinned read of
// the torn line does. Every other change to a pinned transcript (another
// identity, a move between the active and archived homes, a possibly-written
// failed write, a shorter file) fails the read too. A transcript created after
// the instant is empty in the view, and one that left its pinned place is
// never skipped.
type workReplayPin struct {
	files  *TranscriptFiles
	token  uint64
	byID   map[string]pinnedTranscript
	byPath map[string]bool
	inDir  map[string]int
	bytes  int64
}

type pinnedTranscript struct {
	path      string
	info      os.FileInfo
	epoch     uint64
	uncertain bool
	torn      bool
}

// pinWorkReplayHome lists both homes and records each transcript while holding
// the writer lock, which excludes every byte and placement change, so all
// lengths belong to one instant.
func pinWorkReplayHome(files *TranscriptFiles) (*workReplayPin, error) {
	pin := &workReplayPin{files: files, byID: map[string]pinnedTranscript{}, byPath: map[string]bool{}, inDir: map[string]int{}}
	pin.token, _ = transcriptEpochSnapshot(files)
	files.mu.Lock()
	defer files.mu.Unlock()
	for _, home := range []struct {
		dir      string
		optional bool
	}{{files.root, false}, {files.archiveRoot(), true}} {
		entries, err := os.ReadDir(home.dir)
		if errors.Is(err, os.ErrNotExist) && home.optional {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("work replay: pin transcript home: %w", err)
		}
		for _, entry := range entries {
			id, keep, err := retainedTranscriptName(entry, home.dir)
			if err != nil {
				return nil, err
			}
			if !keep {
				continue
			}
			if _, twice := pin.byID[string(id)]; twice {
				return nil, fmt.Errorf("work replay: transcript placement is missing or ambiguous")
			}
			path := filepath.Join(home.dir, entry.Name())
			info, torn, err := transcriptIdentity(path)
			if err != nil {
				return nil, fmt.Errorf("work replay: pin retained transcript: %w", err)
			}
			pin.byID[string(id)] = pinnedTranscript{path: path, info: info, epoch: files.uncertainEpoch[string(id)], uncertain: files.uncertain[string(id)], torn: torn}
			pin.byPath[path] = true
			pin.inDir[home.dir]++
			pin.bytes += info.Size()
		}
	}
	return pin, nil
}

// transcriptIdentity reads the file's identity through an open handle, so it
// names the file at this instant rather than whatever later holds the path,
// and whether its last line is incomplete.
func transcriptIdentity(path string) (os.FileInfo, bool, error) {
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
	if !strings.HasPrefix(name, "gen-") {
		return "", false, nil
	}
	if !strings.HasSuffix(name, ".jsonl") {
		return "", false, fmt.Errorf("work replay: unrecognized transcript filename in %s", filepath.Base(dir))
	}
	info, infoErr := entry.Info()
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
// and with no write made uncertain since. Lines appended between the two
// instants are allowed; a move, replacement, shortening or uncertain write is
// a change.
func (p *workReplayPin) keeps(later *workReplayPin, conversation string) bool {
	if p == nil || later == nil {
		return false
	}
	before, pinned := p.byID[conversation]
	after, still := later.byID[conversation]
	return pinned && still && !after.uncertain && after.path == before.path && os.SameFile(before.info, after.info) &&
		after.info.Size() >= before.info.Size() && after.epoch == before.epoch
}

// open is openWorkReplaySnapshot under the pin: the returned FileInfo is the
// pinned one, so every read stops at the pinned length.
func (p *workReplayPin) open(files *TranscriptFiles, conversation string) (*os.File, string, string, os.FileInfo, uint64, error) {
	entry, pinned := p.byID[conversation]
	if !pinned {
		return nil, "", "", nil, 0, fmt.Errorf("work replay: transcript placement is missing or ambiguous")
	}
	if entry.torn {
		return nil, "", "", nil, 0, fmt.Errorf("work replay: transcript ends in an incomplete line")
	}
	if entry.uncertain {
		// Recovering durability changes the file, which the pinned instant
		// cannot include. The ordinary reader recovers it; the next pin reads
		// the recovered file.
		if file, _, _, _, _, err := openWorkReplaySnapshot(context.Background(), files, conversation); err == nil {
			_ = file.Close()
		}
		return nil, "", "", nil, 0, fmt.Errorf("work replay: transcript write was uncertain when the history was pinned")
	}
	files.mu.Lock()
	path, id, err := workReplayPlacement(files, conversation)
	if err == nil && path != entry.path {
		err = fmt.Errorf("work replay: transcript placement changed")
	}
	var file *os.File
	if err == nil {
		workReplayOpens.Add(1)
		file, err = os.OpenFile(path, os.O_RDWR, 0)
	}
	files.mu.Unlock()
	if err != nil {
		return nil, "", "", nil, 0, err
	}
	// Sync can block on disk. No shared transcript or lifecycle mutex spans it.
	if err = file.Sync(); err != nil {
		_ = file.Close()
		return nil, "", "", nil, 0, fmt.Errorf("work replay: sync retained transcript: %w", err)
	}
	files.mu.Lock()
	err = verifyWorkReplaySnapshotLocked(files, conversation, path, file, entry.info, entry.epoch, true)
	files.mu.Unlock()
	if err != nil {
		_ = file.Close()
		return nil, "", "", nil, 0, err
	}
	return file, path, id, entry.info, entry.epoch, nil
}
