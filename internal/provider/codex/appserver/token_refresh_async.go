package appserver

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
)

// Reuse the connection's bounded, single-use deferred-reply owner. Neither
// credential IO nor reply writing runs on the sole inbound reader.
func (c *Conn) deferTokenRefresh(gate *CapturedAuthSession, env envelope) {
	if !validToolRequestID(env.ID) {
		c.queueToolError(env.ID, "invalid refresh request identity")
		return
	}
	reply, ok := c.reserveToolCall(env.ID)
	if !ok {
		c.queueToolError(env.ID, "token refresh capacity unavailable")
		return
	}
	params := append(json.RawMessage(nil), env.Params...)
	go func() {
		defer func() {
			if recover() != nil {
				reply.reply(nil, errors.New("token refresh failed"))
			}
		}()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		exited := make(chan struct{})
		defer close(exited)
		go func() {
			select {
			case <-c.done:
				cancel()
			case <-exited:
			}
		}()
		result, err := gate.answerTokenRefreshContext(ctx, params)
		if err == nil && (ctx.Err() != nil || gate.state.Load() != authStateReady) {
			result, err = nil, authError("closed")
		}
		slog.Debug("codex token refresh completed off reader", "module", "provider.codex.auth", "succeeded", err == nil)
		reply.reply(result, err)
	}()
}
