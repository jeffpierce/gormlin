package conversation

import (
	"context"
	"time"
)

const (
	// The first pass waits so it never competes with boot and the first chat paint.
	childSlimFirstPass = 3 * time.Minute
	// Later passes catch the briefs of children that finished since; a pass over
	// children already cut reads nothing from disk.
	childSlimEvery = 30 * time.Minute
)

// StartChildSlim runs SlimChildEnvelopes in the background until ctx ends: a
// first pass a few minutes after the call, then every half hour. It never runs on
// a request path; a pass that fails says so in its own log lines and the next one
// tries again.
func (s *Store) StartChildSlim(ctx context.Context) {
	if s == nil || ctx == nil {
		return
	}
	go func() {
		timer := time.NewTimer(childSlimFirstPass)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			if _, err := s.SlimChildEnvelopes(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("conversation.child.slim_pass_failed", "module", "conversation", "cause", err.Error(),
					"effect", "no job file was changed by this pass; the next pass tries again")
			}
			timer.Reset(childSlimEvery)
		}
	}()
}
