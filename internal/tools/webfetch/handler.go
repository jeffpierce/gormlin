package webfetch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/untrustedcontent"
)

const module = "web_fetch"

type errorReply struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	CauseType string `json:"cause_type,omitempty"`
}

// codeEgressRefused is a policy decision (typed refusal); codeEgressCheck is a
// check that could not run (a fault, left untyped).
const (
	codeEgressRefused = "ERR-WEB-FETCH-EGRESS"
	codeEgressCheck   = "ERR-WEB-FETCH-EGRESS-CHECK"
)

// Handler serves web_fetch calls through opener, sharing one process-wide
// admission gate across every agent.
func Handler(opener Opener, check Egress) tools.RichHandler {
	return handler(opener, sharedGate, check)
}

// Egress refuses a destination the calling agent's network policy forbids;
// the error it returns is the refusal's cause. nil means no policy is applied.
type Egress func(ctx context.Context, agent, rawURL string) error

func handler(opener Opener, g *gate, check Egress) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		fetchID := uuid.NewString()
		began := time.Now()
		t, err := parseTarget(call.Arguments)
		if err != nil {
			return refuse(ctx, fetchID, "", &failure{"ERR-WEB-FETCH-URL", err.Error()}, began)
		}
		// No time limit: the call waits for its slot and the page until it is
		// read or the person or parent agent stops it.
		agent := callerAgent(ctx)
		if f := checkEgress(ctx, check, agent, t.URL); f != nil {
			return refuse(ctx, fetchID, t.Host, f, began)
		}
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
			return refuse(ctx, fetchID, t.Host, &failure{"ERR-WEB-FETCH-BROWSER", "the fetch browser was not ready; creation or cleanup may still be settling: " + err.Error()}, began)
		}
		out, f := run(ctx, session)
		closeCtx, closeCancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
		closeErr := session.Close(closeCtx)
		closeCancel()
		if closeErr != nil {
			slog.WarnContext(ctx, "web_fetch browser close not confirmed", "module", module, "effect", "the fetch browser session may still be open", "fetch_id", fetchID, "cause", closeErr)
		}
		if f == nil && out.page.URL != "" && out.page.URL != t.URL {
			// The browser follows redirects itself; a destination it ended on is checked after the fact and withheld.
			f = checkEgress(ctx, check, agent, out.page.URL)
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
	reply := errorReply{Code: f.code, Message: f.message}
	if f.code == codeEgressRefused {
		reply.CauseType = string(seam.RefusalPolicyHold)
	}
	result, err := tools.JSONResult(reply)
	result.IsError = true
	return result, err
}

func succeed(ctx context.Context, fetchID, host string, out outcome, began time.Time) (tools.ToolResult, error) {
	if f := pdfFailure(out.page); f != nil {
		slog.InfoContext(ctx, "web_fetch pdf not extracted", "module", module, "fetch_id", fetchID, "host", host,
			"http_status", out.httpStatus, "content_type", mediaType(out.page.ContentType), "body_bytes", out.page.BodyBytes, "text_chars", len([]rune(out.page.Text)))
		return refuse(ctx, fetchID, host, f, began)
	}
	body := "URL: " + out.page.URL + "\nTitle: " + out.page.Title + "\n\n" + out.page.Text
	frame, err := untrustedcontent.Text(actionName, body)
	if err != nil {
		return refuse(ctx, fetchID, host, &failure{"ERR-WEB-FETCH-FRAME", "the page could not be safely framed, so Gormlin withheld it"}, began)
	}
	execution := tools.ExecutionContextFrom(ctx)
	untrustedcontent.Receipt(ctx, module, string(execution.OperationID), module, "frame", "fetched page content is untrusted", frame)
	textChars := len([]rune(out.page.Text))
	slog.InfoContext(ctx, "web_fetch finished", "module", module, "fetch_id", fetchID, "host", host,
		"outcome", "ok", "http_status", out.httpStatus, "loads", out.loads, "popups_refused", out.popupsRefused,
		"text_chars", textChars, "truncated", out.page.Truncated,
		"document_ready_state", readyState(out.page.DocumentReadyState), "content_type", mediaType(out.page.ContentType),
		"load_ms", out.loadMS, "settle_ms", out.settleMS, "render_wait_ms", out.renderWaitMS, "read_ms", out.readMS, "duration_ms", time.Since(began).Milliseconds())
	meta := fmt.Sprintf(actionName+" ok: fetch_id=%s http_status=%d text_chars=%d text_cap_chars=%d truncated=%t popups_refused=%d",
		fetchID, out.httpStatus, textChars, TextCapChars, out.page.Truncated, out.popupsRefused)
	if out.page.Truncated {
		meta += " truncation_reasons=" + strings.Join(out.page.TruncationReasons, ",")
	}
	if textChars == 0 {
		note := emptyNote(out.page)
		slog.DebugContext(ctx, "web_fetch page empty after render wait", "module", module, "fetch_id", fetchID, "host", host,
			"document_ready_state", readyState(out.page.DocumentReadyState), "render_wait_ms", out.renderWaitMS, "effect", "agent_received_empty_page_note")
		meta += "\nnote: " + note
	}
	return tools.TextResult(meta + "\n" + frame.Text), nil
}

// callerAgent is the agent id egress rows are keyed by.
func callerAgent(ctx context.Context) string {
	if id := tools.ExecutionContextFrom(ctx).StandingAgentID; id != "" {
		return string(id)
	}
	return tools.OriginFromContext(ctx).ID
}

func checkEgress(ctx context.Context, check Egress, agent, rawURL string) *failure {
	if check == nil {
		return nil
	}
	if err := check(ctx, agent, rawURL); err != nil {
		var denied *egress.Denied
		if errors.As(err, &denied) {
			return &failure{codeEgressRefused, err.Error()}
		}
		return &failure{codeEgressCheck, err.Error()}
	}
	return nil
}
