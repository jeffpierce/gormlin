package systemone

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/routing"
)

// Decide asks the pinned decision model which level this message needs: the
// work gate and the tier score, each in its own request on the same state,
// sent in parallel (asked together in one request, Tev1's score answers
// shift). It first confirms the decider is ready (so a missing or replaced
// model is never asked), then bounds both calls together: DecisionTimeout,
// plus the load allowance when Ollama does not list the model as loaded.
// Either request failing fails the decision; there is no one-question rule.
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
		"question_version", routing.QuestionVersion, "questions", routing.WorkQuestionID+","+routing.TierQuestionID,
		"requests", 2, "state_bytes", state.Bytes, "state_capped", state.Capped, "state_cut", state.Cut, "timeout_ms", verdict.TimeoutMS, "model_loaded", loaded)
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	started := time.Now()
	var work, tier asked
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		work = c.ask(callCtx, state.Text, routing.WorkQuestionID, question{Type: "noul", Instructions: routing.WorkQuestionInstructions})
	}()
	go func() {
		defer wg.Done()
		tier = c.ask(callCtx, state.Text, routing.TierQuestionID, question{Type: "score",
			Instructions: routing.TierQuestionInstructions, Criteria: routing.LevelLegend[:]})
	}()
	wg.Wait()
	verdict.LatencyMS = time.Since(started).Milliseconds()
	verdict.WorkLatencyMS, verdict.TierLatencyMS = work.latencyMS, tier.latencyMS
	c.log.Debug("routing: decision replies", "decision_latency_ms", verdict.LatencyMS,
		"work_http_status", work.httpStatus, "work_latency_ms", work.latencyMS, "work_ok", work.err == nil,
		"tier_http_status", tier.httpStatus, "tier_latency_ms", tier.latencyMS, "tier_ok", tier.err == nil)
	for _, call := range []asked{work, tier} {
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
	verdict.Level, verdict.Gate = routing.LevelFor(verdict.WorkP, verdict.P)
	verdict.Score, verdict.Confidence = tierAnswer.Score, tierAnswer.Confidence
	return verdict, nil
}
