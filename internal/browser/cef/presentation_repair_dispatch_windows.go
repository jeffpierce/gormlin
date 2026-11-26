//go:build windows

package cef

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

var errRepairNoHost = errors.New("cef: no active host for presentation repair")

// dispatchRemeasure asks the shell to re-measure off the UI thread. The wait
// happens in a goroutine because RequestStageRemeasureContext dispatches onto
// the CEF UI thread and waits; the caller of this function is that thread.
// A request that cannot start returns its error at once, so the caller hides
// with cause remeasure_failed instead of waiting for the deadline.
func (s *presentationTrace) dispatchRemeasure(log *slog.Logger, handle Handle, episode uint64) error {
	if s.repairs == nil {
		s.repairs = make(chan repairRemeasureResult, repairResultDepth)
	}
	host := getActiveHost()
	if host == nil {
		return errRepairNoHost
	}
	results := s.repairs
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), repairRemeasureTimeout)
		defer cancel()
		result := repairRemeasureResult{handle: handle, episode: episode}
		result.err = host.RequestStageRemeasureContext(ctx)
		// The UI thread drains results on every pump tick; wait at most the
		// re-apply deadline, and say so when the hand-off could not happen.
		hand := time.NewTimer(repairReapplyDeadline)
		defer hand.Stop()
		select {
		case results <- result:
		case <-hand.C:
			log.Warn("browser presentation repair result dropped", "module", moduleBrowser, "receipt", true,
				"handle", handle, "episode", episode, "error", result.err,
				"cause", "result_channel_full", "effect", "episode_settles_by_deadline")
		}
	}()
	return nil
}
