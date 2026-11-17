package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

// stateTee hands every pushed topic to the page publisher and to the host's
// own observer (Deps.StateObserver), so in-process services wake on the same
// report the page does. The observer is told first and never blocks.
type stateTee struct{ page, host seam.StateChangeSink }

func (t stateTee) Changed(topic seam.StateTopic, scope string, revision int64) {
	t.TryChanged(topic, scope, revision)
}

// TryChanged keeps the page publisher's retirement answer for the owners that
// ask for it (onboardinglocal).
func (t stateTee) TryChanged(topic seam.StateTopic, scope string, revision int64) bool {
	t.host.Changed(topic, scope, revision)
	if page, ok := t.page.(interface {
		TryChanged(seam.StateTopic, string, int64) bool
	}); ok {
		return page.TryChanged(topic, scope, revision)
	}
	t.page.Changed(topic, scope, revision)
	return true
}

// publishedStateSink is the sink Publish hands every state source.
func publishedStateSink(page seam.StateChangeSink, observer seam.StateChangeSink) seam.StateChangeSink {
	if observer == nil {
		return page
	}
	return stateTee{page: page, host: observer}
}
