package conversation

import (
	"context"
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

// replayEpochSnapshot makes the pin when the context carries one, so a read that
// cannot pin fails before it starts. The version and idle results are constants
// (0, true): a mutation in progress or a moved epoch is no reason to refuse a
// replay read, which uses what is on disk now. They are kept so callers outside
// this file compile unchanged.
func replayEpochSnapshot(ctx context.Context, files *TranscriptFiles) (uint64, bool, error) {
	if holder := workReplayPinFor(ctx, files); holder != nil {
		if _, err := holder.get(); err != nil {
			return 0, false, err
		}
	}
	return 0, true, nil
}

// lockReplayEpoch used to refuse a replay read whose epoch had moved. It now
// always succeeds and holds nothing; see replayEpochSnapshot.
func lockReplayEpoch(context.Context, *TranscriptFiles, uint64) (func(), bool) {
	return func() {}, true
}
