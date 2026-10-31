package webfetch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/untrustedcontent"
)

const module = "web_fetch"

type errorReply struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Handler serves web_fetch calls through opener, sharing one process-wide
// admission gate across every agent.
func Handler(opener Opener) tools.RichHandler { return handler(opener, sharedGate) }

func handler(opener Opener, g *gate) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		fetchID := uuid.NewString()
		began := time.Now()
		t, err := parseTarget(call.Arguments)
		if err != nil {
			return refuse(ctx, fetchID, "", &failure{"ERR-WEB-FETCH-URL", err.Error()}, began)
		}
		ctx, cancel := context.WithTimeout(ctx, totalTimeout)
		defer cancel()
		release, waited, depth, err := g.acquire(ctx)
		if err != nil {
			f := timeoutFailure(ctx, "waiting for a fetch slot")
			if errors.Is(err, errQueueFull) {
				f = &failure{"ERR-WEB-FETCH-QUEUE-FULL", fmt.Sprintf("%d fetches are already waiting to start (limit %d, one start per second); try again shortly", depth, maxQueued)}
			}
			slog.InfoContext(ctx, "web_fetch queue refused", "module", module, "fetch_id", fetchID, "host", t.Host,
				"queue_depth", depth, "queue_limit", maxQueued, "code", f.code)
			return refuse(ctx, fetchID, t.Host, f, began)
		}
		defer release()
		slog.InfoContext(ctx, "web_fetch started", "module", module, "fetch_id", fetchID, "host", t.Host,
			"queued_ms", waited.Milliseconds(), "queue_depth_at_join", depth, "tool_call_id", call.ID)
		session, err := opener.Open(ctx, t.URL)
		if err != nil {
			return refuse(ctx, fetchID, t.Host, &failure{"ERR-WEB-FETCH-BROWSER", "the fetch browser could not be started: " + err.Error()}, began)
		}
		out, f := run(ctx, session)
		closeCtx, closeCancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
		closeErr := session.Close(closeCtx)
		closeCancel()
		if closeErr != nil {
			slog.WarnContext(ctx, "web_fetch browser close not confirmed", "module", module, "fetch_id", fetchID, "cause", closeErr)
		}
		if f != nil {
			return refuse(ctx, fetchID, t.Host, f, began)
		}
		return succeed(ctx, fetchID, t.Host, out, began)
	}
}

func refuse(ctx context.Context, fetchID, host string, f *failure, began time.Time) (tools.ToolResult, error) {
	slog.InfoContext(ctx, "web_fetch finished", "module", module, "fetch_id", fetchID, "host", host,
		"outcome", "refused", "code", f.code, "cause", f.message, "duration_ms", time.Since(began).Milliseconds())
	result, err := tools.JSONResult(errorReply{Code: f.code, Message: f.message})
	result.IsError = true
	return result, err
}

func succeed(ctx context.Context, fetchID, host string, out outcome, began time.Time) (tools.ToolResult, error) {
	body := "URL: " + out.page.URL + "\nTitle: " + out.page.Title + "\n\n" + out.page.Text
	frame, err := untrustedcontent.Text(module, body)
	if err != nil {
		return refuse(ctx, fetchID, host, &failure{"ERR-WEB-FETCH-FRAME", "the page could not be safely framed, so Gormlin withheld it"}, began)
	}
	execution := tools.ExecutionContextFrom(ctx)
	untrustedcontent.Receipt(ctx, module, string(execution.OperationID), module, "frame", "fetched page content is untrusted", frame)
	textChars := len([]rune(out.page.Text))
	slog.InfoContext(ctx, "web_fetch finished", "module", module, "fetch_id", fetchID, "host", host,
		"outcome", "ok", "http_status", out.httpStatus, "loads", out.loads, "popups_refused", out.popupsRefused,
		"text_chars", textChars, "truncated", out.page.Truncated,
		"load_ms", out.loadMS, "settle_ms", out.settleMS, "read_ms", out.readMS, "duration_ms", time.Since(began).Milliseconds())
	meta := fmt.Sprintf("web_fetch ok: fetch_id=%s http_status=%d text_chars=%d text_cap_chars=%d truncated=%t popups_refused=%d",
		fetchID, out.httpStatus, textChars, TextCapChars, out.page.Truncated, out.popupsRefused)
	if out.page.Truncated {
		meta += " truncation_reasons=" + strings.Join(out.page.TruncationReasons, ",")
	}
	return tools.TextResult(meta + "\n" + frame.Text), nil
}
