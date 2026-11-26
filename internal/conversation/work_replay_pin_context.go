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
	if holder == nil || (dir != holder.files.root && archiveRootOf(dir) != holder.files.archiveRoot()) {
		return nil, nil
	}
	return holder.get()
}

// prepareWorkReplayPin creates the shared snapshot before a pinned scan starts.
func prepareWorkReplayPin(ctx context.Context, files *TranscriptFiles) error {
	if holder := workReplayPinFor(ctx, files); holder != nil {
		_, err := holder.get()
		return err
	}
	return nil
}
