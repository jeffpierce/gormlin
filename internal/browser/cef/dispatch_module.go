package cef

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/diag"
)

type dispatchModuleKey struct{}

// withDispatchModule declares the debug module a dispatch's queued/started/settled
// lines log under. The caller states it; nothing infers it from the message.
func withDispatchModule(ctx context.Context, module string) context.Context {
	if module == "" {
		return ctx
	}
	return context.WithValue(ctx, dispatchModuleKey{}, module)
}

func dispatchModule(ctx context.Context) string {
	if ctx != nil {
		if module, _ := ctx.Value(dispatchModuleKey{}).(string); module != "" {
			return module
		}
	}
	return moduleBrowser
}

// dispatchRetry is which failed posts the caller of a dispatch posts again.
type dispatchRetry uint8

const (
	retryNone     dispatchRetry = iota // nothing posts it again
	retryNotReady                      // posted again only after a not-ready refusal (RetryNotReady)
	retryAll                           // posted again whatever failed (diag.WithRetry)
)

type dispatchRetriedKey struct{}
type retryNotReadyKey struct{}

// RetryNotReady marks ctx for a caller that holds a shell message and posts
// it again only when the shell refuses it because its renderer is not active
// yet (ErrShellNotReady), as the shell's held latest-state policy does. Any
// other failure goes back to whoever posted it, so its settled line keeps its
// WARN unless that poster's own ctx is a try (diag.WithRetry), which retries
// every failure.
func RetryNotReady(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, retryNotReadyKey{}, true)
}

// retriedDispatch is the base context of a dispatch made for a caller with
// ctx. It carries one thing over: which failures the caller posts again (a
// try in progress, diag.WithRetry, retries all; RetryNotReady only a
// not-ready refusal), read now, because the settled line is written after
// the caller has its answer and may have ended the try. The caller decides
// what it retries, never the error alone (logSettled). The caller's
// cancellation does not carry over.
func retriedDispatch(ctx context.Context) context.Context {
	retry := retryNone
	switch {
	case diag.Retrying(ctx):
		retry = retryAll
	case ctx != nil && ctx.Value(retryNotReadyKey{}) != nil:
		retry = retryNotReady
	default:
		return context.Background()
	}
	return context.WithValue(context.Background(), dispatchRetriedKey{}, retry)
}

// dispatchRetried is which failures the dispatch's caller posts again
// (retriedDispatch).
func dispatchRetried(ctx context.Context) dispatchRetry {
	if ctx == nil {
		return retryNone
	}
	retry, _ := ctx.Value(dispatchRetriedKey{}).(dispatchRetry)
	return retry
}
