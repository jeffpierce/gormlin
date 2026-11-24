package introspect

import (
	"context"
	"os"
	"sync"
	"time"
)

const maxCachedLogRanges = 2048

type logRange struct {
	min, max time.Time
	set      bool
}

func (r *logRange) include(stamp time.Time) {
	if !r.set || stamp.Before(r.min) {
		r.min = stamp
	}
	if !r.set || stamp.After(r.max) {
		r.max = stamp
	}
	r.set = true
}

func (r logRange) outside(window logWindow) bool {
	return (!window.since.IsZero() && r.max.Before(window.since)) ||
		(!window.until.IsZero() && r.min.After(window.until))
}

// Both snapshots come from open handles. Identity and change time protect
// against path reuse and in-place rewrites, including a restored mtime.
type logIdentity struct {
	info   os.FileInfo
	change int64
}

func identifyLog(file *os.File, info os.FileInfo) (logIdentity, bool) {
	change := logChangeTime(file)
	return logIdentity{info: info, change: change}, change != 0
}

func (id logIdentity) matches(other logIdentity) bool {
	return id.change == other.change && os.SameFile(id.info, other.info) &&
		id.info.Size() == other.info.Size() && id.info.Mode() == other.info.Mode() &&
		id.info.ModTime().Equal(other.info.ModTime())
}

type cachedLogRange struct {
	identity logIdentity
	bounds   logRange
}

type logRangeCache struct {
	mu      sync.Mutex
	entries map[string]cachedLogRange
}

var logRanges = logRangeCache{entries: make(map[string]cachedLogRange)}

func (c *logRangeCache) lookup(path string, identity logIdentity) (logRange, bool) {
	c.mu.Lock()
	entry, ok := c.entries[path]
	c.mu.Unlock()
	return entry.bounds, ok && entry.identity.matches(identity)
}

// Reopen the path after the clean scan and close, so a rotated, replaced, or
// changed segment cannot publish the bounds collected from its old handle.
func (c *logRangeCache) publish(ctx context.Context, path string, scanned logIdentity, bounds logRange) {
	file, info, err := openRegular(path)
	if err != nil {
		return
	}
	current, verified := identifyLog(file, info)
	if err := file.Close(); err != nil || !verified || !scanned.matches(current) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if _, exists := c.entries[path]; !exists && len(c.entries) >= maxCachedLogRanges {
		for evicted := range c.entries {
			delete(c.entries, evicted)
			break
		}
	}
	c.entries[path] = cachedLogRange{identity: current, bounds: bounds}
}
