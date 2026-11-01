//go:build linux

package cef

/*
#include <stdint.h>
*/
import "C"

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

const (
	nativeInputWindowKey = iota + 1
	nativeInputBrowserKeyPre
	nativeInputBrowserKeyPost
	nativeInputViewFocus
	nativeInputViewBlur
)

var (
	nativeInputEpoch = time.Now()
	nativeInputLast  [6]atomic.Int64
	nativeInputQueue = make(chan nativeInputObservation, 32)
	nativeInputStart sync.Once
	nativeInputSeq   atomic.Uint64
)

type nativeInputObservation struct {
	log      *slog.Logger
	handle   int
	context  string
	phase    string
	observed string
	sequence uint64
}

//export goCefNativeInputObserved
func goCefNativeInputObserved(handle C.int, contextKind C.int, phase C.int) {
	h := getActiveHost()
	if h == nil || !nativeInputDebugEnabled(h.log) {
		return
	}
	phaseIndex := int(phase)
	phaseName := nativeInputPhaseName(phaseIndex)
	if phaseName == "" || phaseIndex >= len(nativeInputLast) {
		return
	}
	now := time.Since(nativeInputEpoch).Nanoseconds()
	last := &nativeInputLast[phaseIndex]
	for {
		previous := last.Load()
		if previous != 0 && now-previous < int64(300*time.Millisecond) {
			return
		}
		if last.CompareAndSwap(previous, now) {
			break
		}
	}
	contextName := rawCode("context_kind", int(contextKind))
	switch int(contextKind) {
	case 1:
		contextName = "content"
	case 2:
		contextName = "shell"
	}
	nativeInputStart.Do(func() {
		go func() {
			for observation := range nativeInputQueue {
				observation.log.Debug("cef.native_input.observed",
					"module", moduleBrowser, "handle", observation.handle,
					"context_kind", observation.context, "phase", observation.phase,
					"observed_at", observation.observed,
					"sequence", observation.sequence)
			}
		}()
	})
	observation := nativeInputObservation{
		log: h.log, handle: int(handle), context: contextName,
		phase: phaseName, observed: time.Now().UTC().Format(time.RFC3339Nano),
		sequence: nativeInputSeq.Add(1),
	}
	select {
	case nativeInputQueue <- observation:
	default:
		// Callback work stays bounded if the debug logger cannot keep up.
	}
}

func nativeInputDebugEnabled(log *slog.Logger) bool {
	if filter, ok := log.Handler().(interface {
		ModuleEnabled(string, slog.Level) bool
	}); ok {
		return filter.ModuleEnabled(moduleBrowser, slog.LevelDebug)
	}
	return log.Enabled(context.Background(), slog.LevelDebug)
}

func nativeInputPhaseName(phase int) string {
	switch phase {
	case nativeInputWindowKey:
		return "window_key_fallback"
	case nativeInputBrowserKeyPre:
		return "browser_pre_key"
	case nativeInputBrowserKeyPost:
		return "browser_post_key"
	case nativeInputViewFocus:
		return "view_focus"
	case nativeInputViewBlur:
		return "view_blur"
	default:
		return ""
	}
}
