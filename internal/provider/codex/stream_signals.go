package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// turnSignals is per-turn observation state for notifications that are not
// assistant text or tool lifecycle: provider errors and retries, model
// reroutes, reasoning, Codex's plan, native compaction, and live output.
type turnSignals struct {
	usage      *seam.Usage
	lastError  *codexTurnError
	lastRetry  *codexTurnError
	retries    int
	retry      statusCard
	compaction statusCard
	reasoning  reasoningTracker
	output     map[string]*outputTail
	// context follows each request against the thread's automatic
	// compaction threshold (native_compaction_watch.go).
	context compactionWatch
	// quiet shows 'Waiting on OpenAI' when the turn makes no model progress
	// (stream_quiet.go). awaitTurn ticks it; progressed and settle feed it.
	quiet quietWatch
	// safetyBuffering counts model/safetyBuffering/updated notifications and
	// safetyBufferingState is the last logged reasons|showBufferingUi
	// (stream_safety.go).
	safetyBuffering      int
	safetyBufferingState string
}

func newTurnSignals() *turnSignals {
	return &turnSignals{reasoning: newReasoningTracker(), output: map[string]*outputTail{}}
}

type turnEmitter struct {
	a         *Adapter
	log       *slog.Logger
	session   *seam.ProviderSession
	sink      seam.StreamSink
	seq       *int64
	messageID seam.OpaqueID
	evidence  *[]seam.Evidence
	signals   *turnSignals
	// ctx, media and binding let a completed imageGeneration item reach the
	// host's model-output media store (stream_images.go).
	ctx     context.Context
	media   seam.ModelMediaStore
	binding seam.BindingCoordinate
	// codexVersion is the answering app-server's version token, or "".
	codexVersion string
	// conversationID names the conversation Codex's plan updates belong to.
	conversationID string
}

func (e turnEmitter) record(status string) {
	*e.evidence = append(*e.evidence, nativeEvidence(status))
}

func (e turnEmitter) coordinates(extra ...any) []any {
	return append([]any{"thread_id", e.session.ProviderSessionID, "turn_id", e.session.ProviderTurnID}, extra...)
}

// progressed runs on every in-turn notification. Model output restarts the
// quiet clock (closing an open 'Waiting on OpenAI' card) and closes an open
// retry card: the retry worked, and the card says so instead of vanishing.
func (e turnEmitter) progressed(method string) error {
	switch method {
	case notifyAgentMessageDelta, notifyItemStarted, notifyItemCompleted, notifyReasoningSummaryDelta, notifyReasoningTextDelta:
	default:
		return nil
	}
	if err := e.signals.quiet.progressed(e, time.Now()); err != nil {
		return err
	}
	if !e.signals.retry.open {
		return nil
	}
	e.log.Info("codex: provider retry recovered", e.coordinates("retries", e.signals.retries, "observed_method", method)...)
	return e.a.closeStatusCard(e.sink, e.seq, e.messageID, &e.signals.retry,
		fmt.Sprintf("Codex recovered after %s and continued the turn.", retryCount(e.signals.retries)))
}

func retryCount(n int) string {
	if n == 1 {
		return "1 retry"
	}
	return strconv.Itoa(n) + " retries"
}

// observeError handles the `error` notification. willRetry=true is Codex's own
// transient retry (429, 5xx, dropped stream); false names the turn's failure.
func (e turnEmitter) observeError(params json.RawMessage) error {
	var wire struct {
		Error     json.RawMessage `json:"error"`
		WillRetry bool            `json:"willRetry"`
	}
	observed, ok := codexTurnError{}, false
	if json.Unmarshal(params, &wire) == nil {
		observed, ok = decodeTurnError(wire.Error)
	}
	if !ok {
		e.log.Warn("codex: provider error notification unqualified", e.coordinates("decision", "kept_turn_open", "effect", "provider error notification ignored")...)
		e.record("turn_error_unqualified")
		return nil
	}
	attrs := e.coordinates("reason", observed.Reason, "http_status", observed.HTTPStatus,
		"will_retry", wire.WillRetry, "provider_message", observed.Message)
	if !wire.WillRetry {
		e.signals.lastError = &observed
		e.log.Warn("codex: provider reported turn error", attrs...)
		e.record("turn_error:" + observed.Reason)
		return nil
	}
	e.signals.retries++
	e.signals.lastRetry = &observed
	// The first retry of a turn warns; later attempts stay findable at Info
	// so a reconnect loop does not flood the log.
	logRetry := e.log.Info
	if e.signals.retries == 1 {
		logRetry = e.log.Warn
	}
	logRetry("codex: provider error, Codex is retrying", append(attrs, "retry", e.signals.retries)...)
	e.record("turn_error_retry:" + observed.Reason)
	if err := e.a.openStatusCard(e.sink, e.seq, e.messageID, &e.signals.retry, statusCardID("codex-retry"),
		"Codex retrying", map[string]any{"reason": observed.Reason}); err != nil {
		return err
	}
	note := "Retry " + strconv.Itoa(e.signals.retries) + ": " + retryReasonText(observed.Reason, observed.HTTPStatus)
	if observed.Message != "" {
		note += " Codex says: " + observed.Message
	}
	return e.a.noteStatusCard(e.sink, e.seq, e.messageID, &e.signals.retry, note)
}

func retryReasonText(reason string, status int) string {
	text := strings.ReplaceAll(reason, "_", " ")
	if status != 0 {
		text += " (HTTP " + strconv.Itoa(status) + ")"
	}
	return text + "."
}

// observeReroute records Codex switching the model mid-turn.
func (e turnEmitter) observeReroute(params json.RawMessage) error {
	var wire struct {
		FromModel string `json:"fromModel"`
		ToModel   string `json:"toModel"`
		Reason    string `json:"reason"`
	}
	if json.Unmarshal(params, &wire) != nil {
		e.log.Warn("codex: model reroute notification unqualified", e.coordinates()...)
		e.record("model_rerouted_unqualified")
		return nil
	}
	from, to, reason := providerSentence(wire.FromModel), providerSentence(wire.ToModel), providerSentence(wire.Reason)
	e.log.Warn("codex: provider rerouted turn to another model", e.coordinates("from_model", from, "to_model", to, "reason", reason)...)
	e.record("model_rerouted:" + reason)
	card := statusCard{}
	if err := e.a.openStatusCard(e.sink, e.seq, e.messageID, &card, statusCardID("codex-reroute"),
		"Codex switched model", map[string]any{"from": from, "to": to, "reason": reason}); err != nil {
		return err
	}
	return e.a.closeStatusCard(e.sink, e.seq, e.messageID, &card,
		"Codex moved this turn from "+from+" to "+to+" (reason: "+reason+"). The rest of the answer comes from "+to+".")
}

// observePlan hands Codex's own plan to the conversation's active goal as step
// progress. With no active goal the update is not a todo list: it stays visible
// as a "Codex plan" card in this turn and is logged at debug.
func (e turnEmitter) observePlan(params json.RawMessage) error {
	var wire struct {
		Plan []struct {
			Step   string `json:"step"`
			Status string `json:"status"`
		} `json:"plan"`
	}
	if json.Unmarshal(params, &wire) != nil {
		e.log.Warn("codex: plan update unqualified", e.coordinates()...)
		return nil
	}
	steps := make([]PlanStep, 0, len(wire.Plan))
	for _, step := range wire.Plan {
		status := "pending"
		switch step.Status {
		case "completed":
			status = "done"
		case "inProgress":
			status = "in_progress"
		}
		steps = append(steps, PlanStep{Text: providerSentence(step.Step), Status: status})
	}
	applied := false
	if observer := planObserver; observer != nil && e.conversationID != "" {
		var err error
		if applied, err = observer(e.ctx, e.conversationID, steps); err != nil {
			e.log.Warn("codex: plan update not applied to the goal", e.coordinates("steps", len(steps), "cause", err.Error(), "effect", "goal plan not updated")...)
			return nil
		}
	}
	if applied {
		e.log.Info("codex: plan update applied to the goal", e.coordinates("steps", len(steps))...)
		return nil
	}
	e.log.Debug("codex: plan update has no active goal; shown as Codex plan output", e.coordinates("steps", len(steps))...)
	card := statusCard{}
	if err := e.a.openStatusCard(e.sink, e.seq, e.messageID, &card, statusCardID("codex-plan"), "Codex plan", map[string]any{"steps": len(steps)}); err != nil {
		return err
	}
	return e.a.closeStatusCard(e.sink, e.seq, e.messageID, &card, planCardText(steps))
}

func planCardText(steps []PlanStep) string {
	if len(steps) == 0 {
		return "Codex cleared its plan."
	}
	var b strings.Builder
	for i, step := range steps {
		mark := map[string]string{"done": "[x]", "in_progress": "[~]"}[step.Status]
		if mark == "" {
			mark = "[ ]"
		}
		fmt.Fprintf(&b, "%d. %s %s\n", i+1, mark, step.Text)
	}
	return strings.TrimRight(b.String(), "\n")
}

// settle closes live cards before the terminal event so none is left running.
func (e turnEmitter) settle(status string) error {
	if err := e.signals.quiet.settle(e, time.Now()); err != nil {
		return err
	}
	if e.signals.retry.open {
		if err := e.a.closeStatusCard(e.sink, e.seq, e.messageID, &e.signals.retry,
			"Codex ended the turn ("+status+") after "+retryCount(e.signals.retries)+"."); err != nil {
			return err
		}
	}
	if e.signals.compaction.open {
		e.compactionUnfinished(status)
		if err := e.a.closeStatusCard(e.sink, e.seq, e.messageID, &e.signals.compaction, "Turn ended before Codex reported its compaction result."); err != nil {
			return err
		}
	}
	return nil
}
