package conversation

import (
	"context"
	"os"
	"strings"
	"sync"
)

// workReplayPinHolder makes a read's pin on its first retained-history read,
// so a caller that never reaches the history never lists it, and every later
// read in the same context shares that one instant.
type workReplayPinHolder struct {
	files *TranscriptFiles
	mu    sync.Mutex
	made  bool
	pin   *workReplayPin
	err   error
}

type workReplayPinKey struct{}

// withWorkReplayPin returns ctx carrying a holder for files' home, or ctx
// itself when it already carries one, so nested reads share the same instant.
func withWorkReplayPin(ctx context.Context, files *TranscriptFiles) (context.Context, *workReplayPinHolder) {
	if holder := workReplayPinFor(ctx, files); holder != nil {
		return ctx, holder
	}
	holder := &workReplayPinHolder{files: files}
	return context.WithValue(ctx, workReplayPinKey{}, holder), holder
}

func (h *workReplayPinHolder) get() (*workReplayPin, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.made {
		h.pin, h.err = pinWorkReplayHome(h.files)
		h.made = true
	}
	return h.pin, h.err
}

// current reports the pin, if one has been made, without making it.
func (h *workReplayPinHolder) current() *workReplayPin {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pin
}

func workReplayPinFor(ctx context.Context, files *TranscriptFiles) *workReplayPinHolder {
	holder, _ := ctx.Value(workReplayPinKey{}).(*workReplayPinHolder)
	if holder == nil || holder.files != files {
		return nil
	}
	return holder
}

// workReplayPinForDir is the pin a walk of dir (an active or archived home)
// reads under, if any.
func workReplayPinForDir(ctx context.Context, dir string) (*workReplayPin, error) {
	holder, _ := ctx.Value(workReplayPinKey{}).(*workReplayPinHolder)
	if holder == nil || (dir != holder.files.root && dir != holder.files.archiveRoot()) {
		return nil, nil
	}
	return holder.get()
}

// replayEpochSnapshot is transcriptEpochSnapshot for a replay read: under a
// pin, the pin itself is the fence, so its token stands for the whole read.
func replayEpochSnapshot(ctx context.Context, files *TranscriptFiles) (uint64, bool, error) {
	if holder := workReplayPinFor(ctx, files); holder != nil {
		pin, err := holder.get()
		if err != nil {
			return 0, false, err
		}
		return pin.token, true, nil
	}
	version, idle := transcriptEpochSnapshot(files)
	return version, idle, nil
}

// lockReplayEpoch is lockTranscriptEpoch for a replay read. Under a pin the
// epoch lock is still taken, so in-memory checks made while it is held stay
// atomic with the start of any mutation; appends do not invalidate the read.
// It never makes the pin: callers may hold other locks, and a version can only
// match a pin an earlier read of the same context already made.
func lockReplayEpoch(ctx context.Context, files *TranscriptFiles, version uint64) (func(), bool) {
	if holder := workReplayPinFor(ctx, files); holder != nil {
		pin := holder.current()
		if pin == nil {
			return nil, false
		}
		epoch := transcriptEpochFor(files)
		epoch.mu.Lock()
		if version != pin.token {
			epoch.mu.Unlock()
			return nil, false
		}
		return epoch.mu.Unlock, true
	}
	return lockTranscriptEpoch(files, version)
}

// retainedTranscriptSize adds up the listed sizes of both homes without
// opening a file or taking the writer lock. It sizes a deadline; it is not
// evidence, and an unreadable home counts as empty.
func retainedTranscriptSize(files *TranscriptFiles) (bytes int64, count int) {
	for _, dir := range []string{files.root, files.archiveRoot()} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !strings.HasPrefix(entry.Name(), "gen-") {
				continue
			}
			if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
				bytes += info.Size()
				count++
			}
		}
	}
	return bytes, count
}
