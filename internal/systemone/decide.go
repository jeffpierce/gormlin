package systemone

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/routing"
)

// Decide asks the pinned decision model which level and effort this message
// needs: the work gate, the tier score and the effort score, each in its own
// request on the same state, sent in parallel (asked together in one request,
// Tev1's score answers shift). It first confirms the decider is ready (so a missing or replaced
// model is never asked), then bounds both calls together: DecisionTimeout,
// plus the load allowance when Ollama does not list the model as loaded.
// Any request failing fails the decision; there is no fewer-question rule.
func (c *Client) Decide(ctx context.Context, state routing.DecisionState) (routing.Verdict, error) {
	status := c.Status(ctx)
	if !status.Ready {
		return routing.Verdict{Model: routing.DecisionModel, Digest: c.digest}, &routing.DecideError{Cause: status.Cause, Message: status.Message}
	}
	loaded := c.loaded(ctx)
	timeout := routing.DecisionTimeout
	if !loaded {
		timeout += routing.DecisionLoadAllowance
	}
	verdict := routing.Verdict{Model: routing.DecisionModel, Digest: c.digest, TimeoutMS: timeout.Milliseconds(), ModelLoaded: loaded}
	c.log.Debug("routing: decision request", "decision_model", routing.DecisionModel, "model_digest", c.digest,
		"question_version", routing.QuestionVersion, "questions", routing.WorkQuestionID+","+routing.TierQuestionID+","+routing.EffortQuestionID,
		"requests", 3, "state_bytes", state.Bytes, "state_capped", state.Capped, "state_cut", state.Cut, "timeout_ms", verdict.TimeoutMS, "model_loaded", loaded)
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	started := time.Now()
	var work, tier, effort asked
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		work = c.ask(callCtx, state.Text, routing.WorkQuestionID, question{Type: "noul", Instructions: routing.WorkQuestionInstructions})
	}()
	go func() {
		defer wg.Done()
		tier = c.ask(callCtx, state.Text, routing.TierQuestionID, question{Type: "score",
			Instructions: routing.TierQuestionInstructions, Criteria: routing.LevelLegend[:]})
	}()
	go func() {
		defer wg.Done()
		effort = c.ask(callCtx, state.Text, routing.EffortQuestionID, question{Type: "score",
			Instructions: routing.EffortQuestionInstructions, Criteria: routing.EffortLegend[:]})
	}()
	wg.Wait()
	verdict.LatencyMS = time.Since(started).Milliseconds()
	verdict.WorkLatencyMS, verdict.TierLatencyMS, verdict.EffortLatencyMS = work.latencyMS, tier.latencyMS, effort.latencyMS
	c.log.Debug("routing: decision replies", "decision_latency_ms", verdict.LatencyMS,
		"work_http_status", work.httpStatus, "work_latency_ms", work.latencyMS, "work_ok", work.err == nil,
		"tier_http_status", tier.httpStatus, "tier_latency_ms", tier.latencyMS, "tier_ok", tier.err == nil,
		"effort_http_status", effort.httpStatus, "effort_latency_ms", effort.latencyMS, "effort_ok", effort.err == nil)
	for _, call := range []asked{work, tier, effort} {
		if failed := requestFailure(ctx, callCtx, call, verdict); failed != nil {
			return verdict, failed
		}
	}
	workAnswer, ok := work.reply.Answers[routing.WorkQuestionID]
	if !ok || workAnswer.Noul == nil || *workAnswer.Noul < 0 || *workAnswer.Noul > 1 {
		return verdict, &routing.DecideError{Cause: routing.DeciderBadReply, Message: fmt.Sprintf(
			"Ollama's decision reply did not give a probability (0-1) for question %q, so this message was not sent.",
			routing.WorkQuestionID)}
	}
	verdict.WorkP = *workAnswer.Noul
	tierAnswer, ok := tier.reply.Answers[routing.TierQuestionID]
	for level := 0; ok && level < routing.Levels; level++ {
		p, has := tierAnswer.Probabilities[strconv.Itoa(level)]
		ok = has && p >= 0 && p <= 1
		verdict.P[level] = p
	}
	if !ok {
		return verdict, &routing.DecideError{Cause: routing.DeciderBadReply, Message: fmt.Sprintf(
			"Ollama's decision reply did not give a probability for each of levels 0-%d of question %q, so this message was not sent.",
			routing.MaxLevel, routing.TierQuestionID)}
	}
	effortAnswer, ok := effort.reply.Answers[routing.EffortQuestionID]
	for i := 0; ok && i < len(routing.EffortLevels); i++ {
		p, has := effortAnswer.Probabilities[strconv.Itoa(i)]
		ok = has && p >= 0 && p <= 1
		verdict.EffortP[i] = p
	}
	if !ok {
		return verdict, &routing.DecideError{Cause: routing.DeciderBadReply, Message: fmt.Sprintf(
			"Ollama's decision reply did not give a probability for each of the %d efforts of question %q, so this message was not sent.",
			len(routing.EffortLevels), routing.EffortQuestionID)}
	}
	if !loaded {
		// The decision just loaded the model: say what Ollama now holds and that it stays.
		res := c.residency(ctx)
		c.log.Info("routing: decision model loaded", "receipt", true, "decision_model", routing.DecisionModel, "model_digest", c.digest,
			"keep_alive", routing.DecisionKeepAlive, "resident_bytes", res.Bytes, "resident_vram_bytes", res.VRAMBytes,
			"expires_at", res.ExpiresAt, "loaded_now", res.Loaded, "load_and_decide_ms", verdict.LatencyMS)
	}
	verdict.Effort = routing.EffortOf(verdict.EffortP)
	verdict.Level, verdict.Gate = routing.LevelFor(verdict.WorkP, verdict.P)
	verdict.Score, verdict.Confidence = tierAnswer.Score, tierAnswer.Confidence
	return verdict, nil
}
