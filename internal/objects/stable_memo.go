package objects

import (
	"context"
	"os"
	"sync"
	"time"
)

// Store copies share a bounded FIFO of verified handles' metadata. The full
// canonical path includes both the store root and validated SHA-256 digest.
// Use f.Stat, not a pathname stat (Windows may defer resolving its file ID).
var stableReads = stableMemo{byPath: make(map[string]*stableScan)}

type stableMemo struct {
	mu     sync.Mutex
	byPath map[string]*stableScan
	paths  [256]string
	next   int
}

type stableScan struct {
	info     os.FileInfo
	done     chan struct{}
	verified bool
}

// No I/O under mu. Only overlapping opens of this exact identity can wait
// for a scan; on cancellation of the other reader or a slow disk, fall back
// to checking our own handle rather than trusting an unfinished scan.
func (m *stableMemo) verify(ctx context.Context, path string, info os.FileInfo, scan, check func() error) error {
	m.mu.Lock()
	prev, present := m.byPath[path]
	if prev != nil && prev.info.Size() == info.Size() && prev.info.ModTime().Equal(info.ModTime()) && os.SameFile(prev.info, info) {
		done := prev.done
		m.mu.Unlock()
		if done == nil {
			return check()
		}
		select {
		case <-ctx.Done():
			return checkContext(ctx, "read")
		case <-done:
			if prev.verified {
				return check()
			}
		case <-time.After(2 * time.Second):
		}
		return scan()
	}
	if !present {
		delete(m.byPath, m.paths[m.next])
		m.paths[m.next] = path
		m.next = (m.next + 1) % len(m.paths)
	}
	entry := &stableScan{info: info, done: make(chan struct{})}
	m.byPath[path] = entry
	m.mu.Unlock()

	err := scan()
	m.mu.Lock()
	entry.verified = err == nil
	close(entry.done)
	entry.done = nil
	if err != nil && m.byPath[path] == entry {
		m.byPath[path] = nil // Keep the FIFO slot but never cache failure.
	}
	m.mu.Unlock()
	return err
}
