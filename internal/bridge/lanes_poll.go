package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

// maxMarkedPolls bounds marks whose request never reached a lane (a reply error
// before Submit); the oldest are not tracked, so the set is simply cleared.
const maxMarkedPolls = 1024

// MarkPoll declares that the request with this correlation id is a polling read:
// its lane lines log under the poll debug module instead of bridge. The router
// calls it at receive, from the schema it declared, before the request is submitted.
func (l *Lanes) MarkPoll(corr string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.polls == nil || len(l.polls) >= maxMarkedPolls {
		l.polls = make(map[string]struct{})
	}
	l.polls[corr] = struct{}{}
}

// IsPoll reports whether corr was declared a polling read and is still in flight.
func (l *Lanes) IsPoll(corr string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.polls[corr]
	return ok
}

func (j laneJob) logModule() string {
	if j.module == "" {
		return string(seam.ModuleBridge)
	}
	return string(j.module)
}
