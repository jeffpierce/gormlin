package compatinfo

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ProbeUsage joins administrative requests to the host's existing usage owner.
// The host supplies the original command and exact leased route attribution.
// Nil is only for isolated callers; production refuses missing accounting.
type ProbeUsage struct {
	Writer interface {
		seam.UsageWriter
		seam.UsageDispatchWriter
	}
	Attribution seam.UsageAttribution
	// Progress runs synchronously before entering a writer that may wait on
	// noncancelable filesystem I/O. The command/resource owner remains alive.
	Progress func(seam.CompatProbeAttempt)
}

type probeAccounting struct {
	parent     context.Context
	usage      *ProbeUsage
	report     *seam.CompatProbeAttempt
	effect     bool
	captureErr error
}

func beginProbeAccounting(ctx context.Context, usage *ProbeUsage, report *seam.CompatProbeAttempt) (*probeAccounting, error) {
	a := &probeAccounting{parent: ctx, usage: usage, report: report}
	report.AttemptID = seam.NewOpaqueID()
	report.AccountingState = "not_configured"
	if usage == nil {
		return a, nil
	}
	if usage.Writer == nil {
		report.AccountingState, report.AccountingCause = "failed", "usage_owner_unavailable"
		return a, typed(report.AccountingCause, 0)
	}
	attr := usage.Attribution
	attr.AttemptID, attr.DispatchOrdinal, attr.AdmittedAt = report.AttemptID, report.Ordinal, time.Now().UTC()
	a.progress("admitting")
	if err := usage.Writer.BeginAttempt(ctx, attr); err != nil {
		report.AccountingState, report.AccountingCause = "failed", "usage_admission_failed"
		var retained interface{ AttemptRetained() bool }
		if errors.As(err, &retained) && retained.AttemptRetained() {
			report.AccountingState = "held"
		}
		var policy seam.TypedError
		if errors.As(err, &policy) {
			switch policy.Code {
			case seam.CodeRequestLimit:
				report.AccountingCause = "probe_request_limit"
			case seam.CodeTimeLimit:
				report.AccountingCause = "probe_time_limit"
			case seam.CodeMoneyLimit:
				report.AccountingCause = "probe_money_limit"
			}
		}
		a.progress(report.AccountingState)
		if ctx.Err() != nil {
			return a, ctx.Err()
		}
		return a, typed(report.AccountingCause, 0)
	}
	a.progress("admitted")
	return a, nil
}

func (a *probeAccounting) BeforeEffect(ctx context.Context, effect seam.UsageEffect) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.usage != nil {
		if err := a.usage.Writer.MarkEffect(ctx, a.report.AttemptID, effect); err != nil {
			return err
		}
	}
	a.effect = true
	return nil
}

func (a *probeAccounting) DispatchStarted(ctx context.Context, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.usage != nil {
		if err := a.usage.Writer.MarkDispatched(ctx, a.report.AttemptID, at); err != nil {
			return err
		}
	}
	a.report.Dispatched = true
	a.progress(a.report.AccountingState)
	return nil
}

func (a *probeAccounting) Observe(_ context.Context, observation seam.UsageObservation) error {
	a.report.Counters = mergeProbeCounters(a.report.Counters, observation.Counters)
	if observation.ProviderRequestID != "" {
		a.report.ProviderRequestID = observation.ProviderRequestID
	}
	if a.usage == nil {
		return nil
	}
	err := a.write("capturing", func(ctx context.Context) error {
		return a.usage.Writer.Observe(ctx, a.report.AttemptID, observation)
	})
	if err != nil {
		a.captureErr = err
		a.report.AccountingCause = "usage_capture_failed"
	}
	a.progress("captured")
	return err
}

func (a *probeAccounting) streamFacts(stream streamObservation) {
	report := a.report
	report.ValidChunks, report.UsageChunks = stream.Chunks, stream.UsageChunks
	report.Terminal, report.StreamComplete, report.ProviderError = stream.Terminal, stream.complete(), stream.ErrorInBody
	report.UsageComplete = report.StreamComplete && stream.UsageComplete
	if report.ProviderRequestID == "" {
		report.ProviderRequestID = stream.RequestID
	}
}

func (a *probeAccounting) finish(out *chatAttempt) {
	report := a.report
	finishedAt := time.Now().UTC()
	a.streamFacts(out.Stream)
	if out.Stream.CaptureErr != nil {
		a.captureErr = out.Stream.CaptureErr
	}
	if a.effect {
		reason := Cause(out.Err)
		if !report.StreamComplete && reason == "" {
			reason = "stream_incomplete"
		}
		if report.StreamComplete && !report.UsageComplete {
			reason = "usage_incomplete"
		}
		if err := openai.ObserveUsage(a.parent, a, out.Stream.Usage, report.ProviderRequestID, report.UsageComplete, reason, probeUsageSource); err != nil {
			a.captureErr = err
		}
	}
	if a.usage != nil {
		outcome, terminal := "completed", seam.StreamMessageCompleted
		if out.Err != nil {
			outcome, terminal = "failed", seam.StreamMessageFailed
		}
		if errors.Is(out.Err, context.Canceled) {
			outcome, terminal = "cancelled", seam.StreamMessageCancelled
		}
		if errors.Is(out.Err, context.DeadlineExceeded) {
			outcome = "interrupted"
		}
		reason := Cause(out.Err)
		if a.captureErr != nil {
			reason = "usage_capture_failed"
		}
		err := a.write("settling", func(ctx context.Context) error {
			return a.usage.Writer.FinishAttempt(ctx, report.AttemptID, seam.UsageAttemptResult{
				TerminalEvent: terminal, Outcome: outcome, Reason: reason, FinishedAt: finishedAt, NoEffectQualified: !a.effect,
			})
		})
		report.AccountingState = "recorded"
		if a.captureErr != nil {
			report.AccountingCause = "usage_capture_failed"
		}
		if err != nil {
			report.AccountingState, report.AccountingCause = "uncertain", "usage_finalization_failed"
		}
		if report.AccountingCause != "" && out.Err == nil {
			out.Err = typed(report.AccountingCause, report.HTTPStatus)
		}
	}
	report.Cause = Cause(out.Err)
	a.progress(report.AccountingState)
}

func (a *probeAccounting) progress(state string) {
	a.report.AccountingState = state
	if a.usage != nil && a.usage.Progress != nil {
		a.usage.Progress(*a.report)
	}
}

func (a *probeAccounting) write(state string, write func(context.Context) error) error {
	a.progress(state)
	started := time.Now()
	// Cooperative budget only: ObserveUsage detaches cancellation, and the
	// shared writer's mutex and filesystem Sync cannot be interrupted here.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(a.parent), 5*time.Second)
	defer cancel()
	err := write(ctx)
	elapsed := time.Since(started)
	a.report.AccountingWaitMS += elapsed.Milliseconds()
	a.report.AccountingBudgetExceeded = a.report.AccountingBudgetExceeded || elapsed >= 5*time.Second
	slog.Info("compat probe accounting returned", "module", "provider.compatinfo", "operation_id", a.usage.Attribution.OperationID,
		"attempt_id", a.report.AttemptID, "phase", state, "duration_ms", elapsed.Milliseconds(),
		"cooperative_budget_exceeded", elapsed >= 5*time.Second, "writer_succeeded", err == nil)
	return err
}
