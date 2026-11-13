// Package depwait lets work report the slow calls it waited on to the code
// that runs it, so a lane's hold receipt can say what a job was doing without
// anyone reading source. Names are fixed call labels (an endpoint path, a
// dependency name), never a body, a credential or a model's text. A context
// without a recorder records nothing.
package depwait

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// maxNames bounds the distinct labels one job keeps; later ones are counted.
const maxNames = 8

type key struct{}

type wait struct {
	name  string
	count int
	total time.Duration
}

// Recorder collects one job's waits in first-seen order.
type Recorder struct {
	mu      sync.Mutex
	waits   []wait
	dropped int
}

// With returns a context whose calls record into the returned Recorder.
func With(ctx context.Context) (context.Context, *Recorder) {
	r := &Recorder{}
	return context.WithValue(ctx, key{}, r), r
}

// Record adds one call of name that took elapsed to the context's recorder.
func Record(ctx context.Context, name string, elapsed time.Duration) {
	if ctx == nil {
		return
	}
	r, _ := ctx.Value(key{}).(*Recorder)
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.waits {
		if r.waits[i].name == name {
			r.waits[i].count++
			r.waits[i].total += elapsed
			return
		}
	}
	if len(r.waits) == maxNames {
		r.dropped++
		return
	}
	r.waits = append(r.waits, wait{name: name, count: 1, total: elapsed})
}

// Summary is "name xN Tms" per label, "; " separated, "" when nothing waited.
func (r *Recorder) Summary() string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	parts := make([]string, 0, len(r.waits)+1)
	for _, w := range r.waits {
		parts = append(parts, fmt.Sprintf("%s x%d %dms", w.name, w.count, w.total.Milliseconds()))
	}
	if r.dropped > 0 {
		parts = append(parts, fmt.Sprintf("%d more calls", r.dropped))
	}
	return strings.Join(parts, "; ")
}
