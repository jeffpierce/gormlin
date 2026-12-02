package palacecontext

import (
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
)

// previousTurnStandInMax bounds how many conversations' stand-ins are kept;
// the oldest goes first.
const previousTurnStandInMax = 256

// previousTurnStandIns keeps, per conversation, the previous-turn whiffs the
// last real turn rendered. The context meter's estimate runs no retrieval
// (whiff_turn.go), so it counts these as its stand-in for the next turn's
// previous-turn whiffs: same share, same byte budget, real hits of this
// conversation. A conversation with no real turn in this process yet (or a
// rolled-over successor before its first turn) has none and the estimate
// counts no previous-turn whiffs.
type previousTurnStandIns struct {
	mu   sync.Mutex
	last map[string]previousTurnShown
}

type previousTurnShown struct {
	at   time.Time
	hits []palace.WhiffRenderedHit
}

func (p *previousTurnStandIns) put(session string, hits []palace.WhiffRenderedHit, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last == nil {
		p.last = map[string]previousTurnShown{}
	}
	p.last[session] = previousTurnShown{at: now, hits: cloneHits(hits)}
	for len(p.last) > previousTurnStandInMax {
		oldest := ""
		for key, shown := range p.last {
			if oldest == "" || shown.at.Before(p.last[oldest].at) {
				oldest = key
			}
		}
		delete(p.last, oldest)
	}
}

func (p *previousTurnStandIns) get(session string) []palace.WhiffRenderedHit {
	p.mu.Lock()
	defer p.mu.Unlock()
	return cloneHits(p.last[session].hits)
}
