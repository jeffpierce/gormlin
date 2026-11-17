package dagcontrol

import "time"

// burstLimit is how many passes a second the DAG loop runs before it waits out the rest of that second.
const burstLimit = 100

// burstGuard notices a loop that is woken without pause. A pass is owed only by a reported change or a due
// retry, so passes back to back mean a producer reports changes without end (or a pass whose own run write
// reports a change it then acts on again). The episode is reported once at WARN with what kept waking the
// loop, and the loop waits out the rest of the second, so such a cycle costs at most burstLimit passes a
// second instead of a core. An idle loop never reaches it.
type burstGuard struct {
	window time.Time
	count  int
	warned bool
}

// admit counts a pass at now and returns how long to wait before running it (zero: run now), and whether
// this is the first held pass of the episode.
func (g *burstGuard) admit(now time.Time) (time.Duration, bool) {
	if now.Sub(g.window) >= time.Second {
		if g.count <= burstLimit {
			g.warned = false // a calm second ends the episode
		}
		g.window, g.count = now, 0
	}
	g.count++
	if g.count <= burstLimit {
		return 0, false
	}
	first := !g.warned
	g.warned = true
	return g.window.Add(time.Second).Sub(now), first
}
