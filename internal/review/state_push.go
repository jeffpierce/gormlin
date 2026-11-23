package review

import (
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type reviewSinkBox struct{ sink seam.StateChangeSink }

// reviewPushes tells the page which runs' review rows moved. The book's lock
// guards touched; the sink is read without it.
type reviewPushes struct {
	sink    atomic.Pointer[reviewSinkBox]
	touched map[string]struct{}
}

// SetStateChangeSink gives the store the sink a run's review changes are
// pushed through (topic review, scoped by the run id).
func (s *Store) SetStateChangeSink(sink seam.StateChangeSink) {
	if s != nil && s.book != nil {
		s.book.pushes.sink.Store(&reviewSinkBox{sink: sink})
	}
}

// changed counts a change to a run's rows in memory (ReviewChanges) and marks
// the run for a push once the book is unlocked. Every write of the book passes
// here: a run written or whose write was attempted (flush), loaded (a run that
// appeared) or let go (a run archived or deleted).
func (b *book) changed(run string) {
	b.changes.Add(1)
	if b.pushes.touched == nil {
		b.pushes.touched = map[string]struct{}{}
	}
	b.pushes.touched[run] = struct{}{}
}

// takeTouched hands over the runs marked since the last unlock; call it with
// the book locked.
func (b *book) takeTouched() []string {
	if len(b.pushes.touched) == 0 {
		return nil
	}
	runs := make([]string, 0, len(b.pushes.touched))
	for run := range b.pushes.touched {
		runs = append(runs, run)
	}
	clear(b.pushes.touched)
	return runs
}

// publishTouched pushes review for each run; call it after the book is unlocked.
func (b *book) publishTouched(runs []string) {
	box := b.pushes.sink.Load()
	if box == nil || box.sink == nil {
		return
	}
	for _, run := range runs {
		box.sink.Changed(seam.StateTopicReview, run, 0)
	}
}
