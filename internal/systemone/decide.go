package systemone

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/jeffpierce/gormlin/internal/routing"
)

type choiceQuestion struct {
	Type         string       `json:"type"`
	Instructions string       `json:"instructions"`
	Criteria     roleCriteria `json:"criteria"`
}

// roleCriteria is a struct, not a map, so the options go out in the declared
// order, efficient first. Order changes Tev1's answer: with Go's sorted map
// keys (capable first) "Rename the variable foo..." scored p(capable) 0.760
// instead of 0.207, and the 11-prompt synthetic set fell from 11/11 to 9/11
// (2026-11-05; the witness misrouted a rename to the capable member).
type roleCriteria struct {
	Efficient string `json:"efficient"`
	Capable   string `json:"capable"`
}

type decideRequest struct {
	Model     string                    `json:"model"`
	State     string                    `json:"state"`
	Questions map[string]choiceQuestion `json:"questions"`
}

type decideReply struct {
	Answers map[string]struct {
		Type          string             `json:"type"`
		Choice        string             `json:"choice"`
		Probabilities map[string]float64 `json:"probabilities"`
		Confidence    float64            `json:"confidence"`
	} `json:"answers"`
	Error string `json:"error"`
}

// maxReplyBytes bounds the decision reply (a few hundred bytes in practice;
// Ollama documents 64 KiB as its request limit).
const maxReplyBytes = 64 << 10

// Decide asks the pinned decision model which role answers this message.
// It first confirms the decider is ready (so a missing or replaced model is
// never asked), then bounds the call: DecisionTimeout, plus the load
// allowance when Ollama does not list the model as loaded.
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
	body, err := json.Marshal(decideRequest{Model: routing.DecisionModel, State: state.Text, Questions: map[string]choiceQuestion{
		routing.QuestionID: {Type: "choice", Instructions: routing.QuestionInstructions,
			Criteria: roleCriteria{Efficient: routing.CriterionEfficient, Capable: routing.CriterionCapable}}}})
	if err != nil {
		return routing.Verdict{}, &routing.DecideError{Cause: routing.DeciderRequestFailed, Message: "The decision request could not be built."}
	}
	verdict := routing.Verdict{Model: routing.DecisionModel, Digest: c.digest, TimeoutMS: timeout.Milliseconds(), ModelLoaded: loaded}
	c.log.Debug("routing: decision request", "decision_model", routing.DecisionModel, "model_digest", c.digest,
		"question_version", routing.QuestionVersion, "state_bytes", state.Bytes, "state_capped", state.Capped,
		"timeout_ms", verdict.TimeoutMS, "model_loaded", loaded)
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	started := time.Now()
	reply, httpStatus, err := c.post(callCtx, body)
	verdict.LatencyMS = time.Since(started).Milliseconds()
	c.log.Debug("routing: decision reply", "http_status", httpStatus, "decision_latency_ms", verdict.LatencyMS, "ok", err == nil)
	var notJSON *badJSON
	switch {
	case errors.As(err, &notJSON):
		return verdict, &routing.DecideError{Cause: routing.DeciderBadReply, Message: fmt.Sprintf(
			"Ollama's decision reply could not be read (%s), so this message was not sent.", bounded(notJSON.Error()))}
	case err != nil && errors.Is(callCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil:
		return verdict, &routing.DecideError{Cause: routing.DeciderTimeout, Message: fmt.Sprintf(
			"The decision model did not answer within %d ms (model loaded: %t), so this message was not sent. Send it again, or choose a model.",
			verdict.TimeoutMS, loaded)}
	case err != nil:
		return verdict, &routing.DecideError{Cause: routing.DeciderRequestFailed, Message: fmt.Sprintf(
			"The decision request to Ollama failed (%s), so this message was not sent.", netCause(err))}
	case httpStatus != http.StatusOK:
		return verdict, &routing.DecideError{Cause: routing.DeciderHTTPStatus, Message: fmt.Sprintf(
			"Ollama answered the decision request with HTTP %d (%s), so this message was not sent.", httpStatus, bounded(reply.Error))}
	}
	answer, ok := reply.Answers[routing.QuestionID]
	pCapable, hasCapable := answer.Probabilities[string(routing.RoleCapable)]
	if !ok || !hasCapable || pCapable < 0 || pCapable > 1 {
		return verdict, &routing.DecideError{Cause: routing.DeciderBadReply, Message: fmt.Sprintf(
			"Ollama's decision reply had no p(%s) for question %q, so this message was not sent.", routing.RoleCapable, routing.QuestionID)}
	}
	verdict.Role, verdict.PCapable, verdict.Confidence = routing.RoleFor(pCapable), pCapable, answer.Confidence
	verdict.Probabilities = answer.Probabilities
	return verdict, nil
}

// post sends one decision request; the reply is decoded for 200 and for an
// error status (Ollama puts its cause in "error").
func (c *Client) post(ctx context.Context, body []byte) (decideReply, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/systemone", bytes.NewReader(body))
	if err != nil {
		return decideReply{}, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return decideReply{}, 0, err
	}
	defer resp.Body.Close()
	var reply decideReply
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReplyBytes))
	if err != nil {
		return reply, resp.StatusCode, err
	}
	if err := json.Unmarshal(raw, &reply); err != nil && resp.StatusCode == http.StatusOK {
		return reply, resp.StatusCode, &badJSON{err}
	}
	return reply, resp.StatusCode, nil
}

type badJSON struct{ err error }

func (b *badJSON) Error() string { return "the reply was not JSON: " + b.err.Error() }

func bounded(text string) string {
	if text == "" {
		return "no cause given"
	}
	if len(text) > 200 {
		return text[:200]
	}
	return text
}
