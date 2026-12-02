package palace

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
)

// embeddingConnRecord is what one embedding request learned about its
// connection; the 'palace embedding request' receipt logs it.
type embeddingConnRecord struct {
	log        *slog.Logger
	reused     bool   // the final attempt's connection came from the pool
	retried    bool   // a reused connection failed and the POST was sent once more
	retryCause string // why the first attempt was retried
}

type embeddingConnKey struct{}

func withEmbeddingConnRecord(ctx context.Context, record *embeddingConnRecord) context.Context {
	return context.WithValue(ctx, embeddingConnKey{}, record)
}

// doEmbeddingRequest sends req and, only when it failed on a reused keep-alive
// connection (the embedder restarted or dropped it while idle), sends it once
// more on a fresh one. net/http already resends a request it never wrote
// (req.GetBody is set by NewRequestWithContext for the byte body); a POST it
// did write is not resent by net/http, so that case is handled here. Never
// more than one retry, and the request context bounds both attempts.
func doEmbeddingRequest(ctx context.Context, client *http.Client, req *http.Request) (*http.Response, error) {
	record, _ := ctx.Value(embeddingConnKey{}).(*embeddingConnRecord)
	if record == nil {
		record = &embeddingConnRecord{}
	}
	resp, reused, err := tracedEmbeddingDo(client, req)
	record.reused = reused
	if err == nil || ctx.Err() != nil || !reused || req.GetBody == nil {
		return resp, err
	}
	cause, ok := reusedConnFailure(err)
	if !ok {
		return resp, err
	}
	body, bodyErr := req.GetBody()
	if bodyErr != nil {
		return resp, err
	}
	// Every idle connection to an embedder that dropped one is suspect; the
	// retry dials anew, and later requests do not trip on the rest.
	client.CloseIdleConnections()
	record.retried, record.retryCause = true, cause
	if record.log != nil {
		record.log.Debug("palace embedding retry on fresh connection", "module", "palace", "retry_cause", cause,
			"first_error", err.Error())
	}
	retry := req.Clone(req.Context())
	retry.Body = body
	resp, reused, err = tracedEmbeddingDo(client, retry)
	record.reused = reused
	return resp, err
}

func tracedEmbeddingDo(client *http.Client, req *http.Request) (*http.Response, bool, error) {
	var reused atomic.Bool
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { reused.Store(info.Reused) }}
	resp, err := client.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	return resp, reused.Load(), err
}

// reusedConnFailure names the failures a dead pooled connection produces: the
// peer closed it (EOF, or net/http's "server closed idle connection") or reset
// it during the write or the read of the reply.
func reusedConnFailure(err error) (string, bool) {
	switch {
	case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
		return "conn_eof", true
	case strings.Contains(err.Error(), "server closed idle connection"):
		return "server_closed_idle", true
	}
	var op *net.OpError
	if errors.As(err, &op) && (op.Op == "read" || op.Op == "write") {
		return "conn_" + op.Op + "_failed", true
	}
	return "", false
}
