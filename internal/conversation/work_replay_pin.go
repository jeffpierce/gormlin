package conversation

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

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
}

type pinnedTranscript struct {
	path      string
	info      os.FileInfo
	epoch     uint64
	uncertain bool
	torn      bool
}

// pinWorkReplayHome lists both homes and records each transcript while holding
// the state lock of every transcript it lists, which excludes every byte and
// placement change of those transcripts, so all lengths belong to one instant.
// Pins are serialized against each other (pinMu), so taking the locks of
// transcripts found by a later listing cannot deadlock two pins; every other
// goroutine holds at most one state lock and never waits for a pin.
func pinWorkReplayHome(files *TranscriptFiles) (*workReplayPin, error) {
	started := time.Now()
	files.pinMu.Lock()
	defer files.pinMu.Unlock()
	pin := &workReplayPin{files: files, byID: map[string]pinnedTranscript{}, byPath: map[string]bool{}, inDir: map[string]int{}}
	pin.token, _ = transcriptEpochSnapshot(files)
	held := map[string]func(){}
	defer func() {
		for _, unlock := range held {
			unlock()
		}
	}()
	// Lock what a listing names, then list again under those locks, until a
	// listing names nothing that is not already locked.
	var listed []workReplayHomeEntry
	for attempt := 0; ; attempt++ {
		var err error
		if listed, err = listWorkReplayHomes(files); err != nil {
			return nil, err
		}
		var fresh []string
		for _, entry := range listed {
			if _, ok := held[entry.id]; !ok {
				fresh = append(fresh, entry.id)
			}
		}
		if len(fresh) == 0 {
			break
		}
		if attempt >= 8 {
			return nil, fmt.Errorf("work replay: transcript homes kept changing while they were pinned")
		}
		sort.Strings(fresh)
		for _, id := range fresh {
			held[id] = files.lockConv(id, "work_replay_pin")
		}
	}
	for _, entry := range listed {
		if _, twice := pin.byID[entry.id]; twice {
			return nil, fmt.Errorf("work replay: transcript placement is missing or ambiguous")
		}
		info, torn, err := transcriptIdentity(entry.path)
		if err != nil {
			return nil, fmt.Errorf("work replay: pin retained transcript: %w", err)
		}
		pin.byID[entry.id] = pinnedTranscript{path: entry.path, info: info, epoch: files.uncertainEpochOf(entry.id), uncertain: files.isUncertain(entry.id), torn: torn}
		pin.byPath[entry.path] = true
		pin.inDir[entry.dir]++
	}
	slog.Default().Info("conversation work replay pinned", "module", string(seam.ModuleConversation),
		"transcripts", len(listed), "elapsed_ms", time.Since(started).Milliseconds())
	return pin, nil
}

type workReplayHomeEntry struct {
	id, path, dir string
}

// listWorkReplayHomes names the retained transcripts of the active home and
// of the archive, in directory order.
func listWorkReplayHomes(files *TranscriptFiles) ([]workReplayHomeEntry, error) {
	var out []workReplayHomeEntry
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
			if keep {
				out = append(out, workReplayHomeEntry{id: string(id), path: filepath.Join(home.dir, entry.Name()), dir: home.dir})
			}
		}
	}
	return out, nil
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
	unlock := files.lockConv(conversation, "work_replay_pin_open")
	path, id, err := workReplayPlacement(files, conversation)
	if err == nil && path != entry.path {
		err = fmt.Errorf("work replay: transcript placement changed")
	}
	var file *os.File
	if err == nil {
		workReplayOpens.Add(1)
		file, err = os.OpenFile(path, os.O_RDWR, 0)
	}
	unlock()
	if err != nil {
		return nil, "", "", nil, 0, err
	}
	// Sync can block on disk. No shared transcript or lifecycle mutex spans it.
	if err = file.Sync(); err != nil {
		_ = file.Close()
		return nil, "", "", nil, 0, fmt.Errorf("work replay: sync retained transcript: %w", err)
	}
	err = func() error {
		defer files.lockConv(conversation, "work_replay_pin_verify")()
		return verifyWorkReplaySnapshotLocked(files, conversation, path, file, entry.info, entry.epoch, true)
	}()
	if err != nil {
		_ = file.Close()
		return nil, "", "", nil, 0, err
	}
	return file, path, id, entry.info, entry.epoch, nil
}
