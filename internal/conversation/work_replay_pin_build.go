package conversation

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxPinAttempts bounds how often a pin starts over because a transcript was
// archived, restored or deleted while it was being made.
const maxPinAttempts = 8

// transcriptPlacements counts, per transcript home, the archives, restores and
// deletes that changed where a transcript lives (the home's mutation epoch is
// the key, so an archive view shares its active home's counter). Appends do
// not count: they only grow a file and never change what a pin concludes.
var transcriptPlacements sync.Map // *transcriptMutationEpoch -> *atomic.Uint64

func placementCounter(files *TranscriptFiles) *atomic.Uint64 {
	value, _ := transcriptPlacements.LoadOrStore(transcriptEpochFor(files), new(atomic.Uint64))
	return value.(*atomic.Uint64)
}

// notePlacementChange is called by an archive, restore or delete while it still
// holds the conversation's state lock, after the file moved or went. A pin that
// captured that conversation after the change took the lock after this call;
// one that listed the homes around it sees the count differ and starts over.
func (f *TranscriptFiles) notePlacementChange() { placementCounter(f).Add(1) }

// pinWorkReplayHome records the identity and length of every retained
// transcript in both homes, taking one conversation's state lock at a time and
// only for as long as that conversation's file is opened and measured, so no
// conversation ever waits for another's capture and no append waits for the
// whole pin. Each transcript is pinned at its own moment inside the pin's
// window. That is enough for every reader of a pin: a line appended after a
// transcript was pinned lies past its pinned length and cannot change what the
// read concludes, and the callers hold the reservation of the command they look
// for, so no line for it can appear after the pin starts.
//
// What the old all-locks pin also gave was a listing that no archive or
// restore could split: restoring a transcript between the listing of the
// active home and of the archive makes it appear in neither, and archiving one
// makes it appear in both. placementCounter closes that. A pin whose window
// saw any placement change starts over (the next listing is whole), and
// eight attempts of change in a row fail the pin rather than guess.
func pinWorkReplayHome(files *TranscriptFiles) (*workReplayPin, error) {
	started := time.Now()
	counter := placementCounter(files)
	for attempt := 1; ; attempt++ {
		before := counter.Load()
		pin, maxHold, err := buildWorkReplayPin(files)
		moved := counter.Load() != before
		if err == nil && !moved {
			slog.Default().Info("conversation work replay pinned", "module", string(seam.ModuleConversation),
				"transcripts", len(pin.byID), "elapsed_ms", time.Since(started).Milliseconds(),
				"max_lock_hold_ms", maxHold.Milliseconds(), "attempts", attempt)
			return pin, nil
		}
		if !moved {
			return nil, err
		}
		cause := "a transcript was archived, restored or deleted while the home was being pinned"
		slog.Default().Info("conversation work replay pin restarted", "module", string(seam.ModuleConversation),
			"attempt", attempt, "elapsed_ms", time.Since(started).Milliseconds(), "cause", cause, "error", fmt.Sprint(err))
		if attempt >= maxPinAttempts {
			return nil, fmt.Errorf("work replay: transcript homes kept changing while they were pinned")
		}
	}
}

// buildWorkReplayPin is one listing of both homes and one capture of each
// transcript it names. maxHold is the longest any conversation's lock was held.
func buildWorkReplayPin(files *TranscriptFiles) (pin *workReplayPin, maxHold time.Duration, err error) {
	pin = &workReplayPin{files: files, byID: map[string]pinnedTranscript{}, byPath: map[string]bool{}, inDir: map[string]int{}}
	pin.token, _ = transcriptEpochSnapshot(files)
	listed, err := listWorkReplayHomes(files)
	if err != nil {
		return nil, 0, err
	}
	for _, entry := range listed {
		if _, done := pin.byID[entry.id]; done {
			// Listed in both homes: it moved between the two listings, or it
			// really is in both. The capture of the first mention resolved
			// its placement under its lock, so that is the answer.
			continue
		}
		hold, captureErr := pin.capture(files, entry.id)
		maxHold = max(maxHold, hold)
		if captureErr != nil {
			return nil, maxHold, captureErr
		}
	}
	return pin, maxHold, nil
}

// capture pins one conversation under its own state lock, which excludes every
// byte and placement change of that transcript while it is measured. It
// resolves the placement itself, so a transcript that moved since the listing
// is pinned where it now is, and one present in both homes or neither fails.
func (p *workReplayPin) capture(files *TranscriptFiles, id string) (hold time.Duration, err error) {
	unlock := files.lockConv(id, "work_replay_pin")
	held := time.Now()
	defer func() { hold = time.Since(held); unlock() }()
	path, _, err := workReplayPlacement(files, id)
	if err != nil {
		return 0, err
	}
	info, torn, err := transcriptIdentity(path)
	if err != nil {
		return 0, fmt.Errorf("work replay: pin retained transcript: %w", err)
	}
	dir := files.root
	if path != filepath.Join(files.root, filepath.Base(path)) {
		dir = files.archiveRoot()
	}
	p.byID[id] = pinnedTranscript{path: path, info: info, epoch: files.uncertainEpochOf(id), uncertain: files.isUncertain(id), torn: torn}
	p.byPath[path] = true
	p.inDir[dir]++
	return 0, nil
}
