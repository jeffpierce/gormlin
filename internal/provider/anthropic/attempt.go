package anthropic

import (
	"context"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// UnitKindAttempt is the unit_kind of one Messages POST: its request, the
// answer, and for the final attempt the decoded reply. A refusal before the
// first send ends attempt 1 with effect_state none.
const UnitKindAttempt = "provider.anthropic.attempt"

// run is one Dispatch: the encoded body, the recovery plan and its budgets,
// shared by every attempt.
type run struct {
	a           *Adapter
	req         seam.DispatchRequest
	sink        seam.StreamSink
	adjustments *[]seam.RequestAdjustment
	cred        seam.HTTPCredentialHandle
	body        []byte
	encoded     []seam.RequestAdjustment
	plan        sendPlan
	replays     map[string]int
	trace       seam.OpaqueID
	log         *slog.Logger // DEBUG lines and the SSE codec's identity only
	// effectReached: BeforeEffect ran, so a request may have left.
	effectReached bool
}

func (a *Adapter) dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink, adjustments *[]seam.RequestAdjustment) (seam.DispatchOutcome, error) {
	r := &run{a: a, req: req, sink: sink, adjustments: adjustments, replays: map[string]int{}, trace: req.Command.TraceID,
		log: a.log.With(seam.LogKeyOperationID, string(req.Command.OperationID), seam.LogKeyTraceID, string(req.Command.TraceID))}
	r.plan.dropBlock = rememberedBindingMode(req.Binding) == "drop_block"
	if limit, ok := outputLimits.Load(recoveryKey(req.Binding)); ok && recoveryScopeComplete(req.Binding) {
		r.plan.maxTokens = limit.(int)
	}
	if r.trace == "" && diag.UnitFrom(ctx) == nil {
		r.trace = seam.NewOpaqueID() // every attempt of this dispatch shares one trace
	}
	for n := 1; ; n++ {
		out, err, replay := r.attempt(ctx, n)
		if !replay {
			return out, err
		}
	}
}

// attempt is one POST. replay is true when Anthropic rejected it for a reason
// it documents a fix for and the fix's budget allows another attempt; the
// attempt is then superseded and its rejection is its cause.
func (r *run) attempt(ctx context.Context, n int) (out seam.DispatchOutcome, err error, replay bool) {
	ctx, unit := diag.StartUnit(ctx, r.a.log, diag.UnitSpec{Kind: UnitKindAttempt,
		OperationID: r.req.Command.OperationID, TraceID: r.trace})
	// Ends the unit, or holds it for the retry owner's decision; a replay this
	// adapter makes itself is settled already and ends at once (EndAttempt).
	defer provider.EndAttempt(ctx, unit, r.req.Binding, &out, &err, &replay)
	unit.Set("attempt", n)
	// Every attempt names its binding and revision: a documented replay is a
	// separate POST and its event must stand alone.
	noteBinding(unit, r.req)
	provider.NoteHTTPAttempt(ctx, unit)
	if n == 1 {
		if out, err, ok := r.preflight(unit); !ok {
			return out, err, false
		}
	}
	wire, beta, applied := applySendPlan(r.body, r.plan)
	if applied.maxTokens > 0 && n == 1 {
		unit.Set("max_tokens_clamped_to_learned_limit", applied.maxTokens)
	}
	noteRequest(unit, r.req, wire, append(seam.CloneRequestAdjustments(r.encoded), recoveryAdjustments(r.body, wire, applied)...))
	trace := &sendTrace{}
	var effect func(context.Context) error
	if n == 1 {
		effect = r.beforeEffect // later attempts' effect boundary is already recorded
	}
	stopHeaders := unit.Stage("response_headers")
	resp, sendErr := r.a.transport.send(ctx, wire, r.cred, effect, beta, trace)
	stopHeaders()
	sent := sendResult{err: sendErr, wire: wire, trace: trace, applied: applied}
	if sendErr != nil {
		*r.adjustments = append(*r.adjustments, recoveryAdjustments(r.body, wire, applied)...)
		out, err = r.a.sendFailed(ctx, unit, sent, r.effectReached)
		return out, err, false
	}
	unit.SetEffect(seam.EffectObserved)
	noteResponse(unit, resp, applied)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		// Only an accepted request hands the inbox input over.
		seam.ObserveProviderHandoff(ctx, r.req.UsageObserver)
		*r.adjustments = append(*r.adjustments, recoveryAdjustments(r.body, wire, applied)...)
		out, err = r.decode(ctx, unit, resp, wire)
		return out, err, false
	}
	sent.ev, sent.perr = captureNon2xx(resp)
	_, canDropBlock := withDropBlock(wire)
	next, decision, kind := nextSendPlan(applied, resp.StatusCode, sent.perr, r.req.Binding, canDropBlock)
	unit.Set("request_id", sent.ev.ProviderRequestID)
	if decision != "" && r.replays[kind] < replayBudget[kind] {
		r.replays[kind]++
		r.plan = next
		unit.Set("recovery", decision)
		unit.SetOutcome(seam.UnitOutcomeSuperseded)
		unit.SetCause(seam.Cause{Source: "anthropic.messages", Type: "documented_recovery", Phase: seam.PhaseProvider,
			Retryability: seam.RetrySafeNow, Detail: fmt.Sprintf("HTTP %d before generation; replaying with %s", resp.StatusCode, decision)})
		return seam.DispatchOutcome{}, nil, true
	}
	if decision != "" {
		unit.Set("recovery_budget_exhausted", decision)
	}
	*r.adjustments = append(*r.adjustments, recoveryAdjustments(r.body, wire, applied)...)
	out, err = httpFailed(ctx, unit, r.req, sent)
	return out, err, false
}

// preflight qualifies the credential and encodes the body once, before any
// request: a failure here sends nothing.
func (r *run) preflight(unit *diag.Unit) (seam.DispatchOutcome, error, bool) {
	// HTTPCredentialHandle, not the resolver's choice of lane: a route bound
	// to a process-environment credential is a wiring bug this adapter must
	// refuse rather than silently accept (ports.go:18-20, HTTPCredentialHandle
	// vs ProcessCredentialHandle split).
	cred, ok := r.req.Credential.(seam.HTTPCredentialHandle)
	if !ok {
		started := false
		unit.SetEffect(seam.EffectNone)
		unit.SetCause(seam.Cause{Source: "provider.anthropic", Type: "http_credential_required", Phase: seam.PhaseCredential,
			Detail: "credential handle does not support HTTP application; wiring defect"})
		return seam.DispatchOutcome{Started: &started}, fmt.Errorf(
			"anthropic: credential handle does not support HTTP application (auth_class=%s)", r.req.Credential.AuthClass()), false
	}
	stop := unit.Stage("encode")
	body, encoded, err := encodeBody(r.a.requestCodec, r.req)
	stop()
	if err != nil {
		out, refused := preflightRefused(unit, err)
		return out, refused, false
	}
	r.cred, r.body, r.encoded = cred, body, encoded
	*r.adjustments = encoded
	return seam.DispatchOutcome{}, nil, true
}

// beforeEffect is the usage effect marker; it runs once, before the first send.
// The transport applies the credential while building its HTTP request; if
// that fails, BeforeEffect is never reached and no provider request can have
// been sent, a fact the host's terminal classifier keeps.
func (r *run) beforeEffect(effectCtx context.Context) error {
	r.effectReached = true
	if r.req.UsageObserver == nil {
		return nil
	}
	if err := r.req.UsageObserver.BeforeEffect(effectCtx, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
		return err
	}
	if marker, ok := r.req.UsageObserver.(seam.UsageDispatchObserver); ok {
		return marker.DispatchStarted(effectCtx, time.Now().UTC())
	}
	return nil
}

// noteResponse records the answer's status and what this attempt's body
// carried for preserved-thinking recovery.
func noteResponse(unit *diag.Unit, resp *http.Response, applied sendPlan) {
	mediaType, _, mediaErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mediaErr != nil || len(mediaType) > 128 {
		mediaType = "unavailable"
	}
	unit.Set("status", resp.StatusCode)
	unit.Set("response_media_type", mediaType)
	if applied.dropBlock || applied.strip {
		unit.Set("thinking_drop_block", applied.dropBlock)
		unit.Set("thinking_stripped", applied.strip)
		unit.Set("thinking_blocks_stripped", applied.stripped)
	}
}
