package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

// laneMark is what the router knows about a request when it is received: its
// schema (named by the lane's hold receipt) and whether it is a polling read.
// admitted is set when a lane job holds the mark; settling that job removes it.
type laneMark struct {
	schema   string
	poll     bool
	admitted bool
}

// MarkReceived records a received request's schema and whether it is a polling
// read (its lane lines then log under the poll debug module). The router calls
// it before the request is routed and ReleaseMark after.
func (l *Lanes) MarkReceived(corr, schema string, poll bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.marks == nil {
		l.marks = make(map[string]laneMark)
	}
	l.marks[corr] = laneMark{schema: schema, poll: poll}
}

// MarkPoll declares that the request with this correlation id is a polling read.
func (l *Lanes) MarkPoll(corr string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.marks == nil {
		l.marks = make(map[string]laneMark)
	}
	mark := l.marks[corr]
	mark.poll = true
	l.marks[corr] = mark
}

// ReleaseMark drops the mark of a request that no lane job admitted (a reply
// error or an immediate answer), so marks exist only for work in flight.
func (l *Lanes) ReleaseMark(corr string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if mark, ok := l.marks[corr]; ok && !mark.admitted {
		delete(l.marks, corr)
	}
}

// IsPoll reports whether corr was declared a polling read and is still in flight.
func (l *Lanes) IsPoll(corr string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.marks[corr].poll
}

// admitMarkLocked binds corr's mark to the job being queued and returns it.
// Callers hold l.mu.
func (l *Lanes) admitMarkLocked(corr string) laneMark {
	mark, ok := l.marks[corr]
	if ok {
		mark.admitted = true
		l.marks[corr] = mark
	}
	return mark
}

func (j laneJob) logModule() string {
	if j.module == "" {
		return string(seam.ModuleBridge)
	}
	return string(j.module)
}
