package palace

import (
	"context"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
)

// embeddingConnRecord is what one embedding request learned about its
// connection; the 'palace embedding request' receipt logs it.
type embeddingConnRecord struct {
	reused   bool  // the connection that carried the last attempt came from the pool
	attempts int32 // connections net/http handed this request; >1 means net/http resent it
}

type embeddingConnKey struct{}

func withEmbeddingConnRecord(ctx context.Context, record *embeddingConnRecord) context.Context {
	return context.WithValue(ctx, embeddingConnKey{}, record)
}

// doEmbeddingRequest sends req once and records which connection carried it.
// It never resends a request itself: a client cannot tell "written but never
// read" from "read and computed, then the embedder died", so a request that
// failed after it was written returns its real failure and the callers
// (auto-embed retry, index runs) decide whether to try again later. net/http's
// own resend of a request it never wrote on a reused connection (GetBody is
// set by NewRequestWithContext) stays in place; attempts counts it.
func doEmbeddingRequest(ctx context.Context, client *http.Client, req *http.Request) (*http.Response, error) {
	var reused atomic.Bool
	var attempts atomic.Int32
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		attempts.Add(1)
		reused.Store(info.Reused)
	}}
	resp, err := client.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	if record, _ := ctx.Value(embeddingConnKey{}).(*embeddingConnRecord); record != nil {
		record.reused, record.attempts = reused.Load(), attempts.Load()
	}
	return resp, err
}
