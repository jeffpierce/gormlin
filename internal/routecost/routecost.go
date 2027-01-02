// Package routecost prices one message on each of Auto's candidate members,
// so Auto can take the cheapest model at or above the decided level with its
// prompt cache state counted (project lead, 2026-11-05 21:19). Every input has one
// authority: the prefix, reply and cache lifetimes come from the usage log,
// the rates and arithmetic from pricing through usage valuation's request
// rules (usagevaluation.Evaluator.Quote). The one estimate is the message being
// sent, which the caller sizes with the compaction estimator (pending.go); the
// request's size is the prefix, the reply that joins it and that message.
// A candidate whose price cannot be computed is reported with its typed cause
// and left out; a price is never guessed.
package routecost

import (
	"context"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextwindow"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// UsageReader is the usage log as the cost choice reads it (usage.Store).
type UsageReader interface {
	RecentConversationAttempts(ctx context.Context, conversationID seam.OpaqueID, limit int) ([]seam.UsageAttemptView, error)
	RecentAccountAttempts(ctx context.Context, accountID seam.OpaqueID, limit int) ([]seam.UsageAttemptView, error)
}

// Quoter prices a request that has not happened (usagevaluation.Evaluator).
type Quoter interface {
	Quote(ctx context.Context, view seam.UsageAttemptView) (seam.PricingEstimate, string)
}

// historyLimit bounds how far back one conversation is read; accountSample is
// the first message's expected-output sample (the project lead: the median of the
// account's last 20 requests).
const (
	historyLimit  = 200
	accountSample = 20
)

// Estimator implements the message authority's cost source.
type Estimator struct {
	usage UsageReader
	quote Quoter
	now   func() time.Time
}

func New(usage UsageReader, quote Quoter) *Estimator {
	return &Estimator{usage: usage, quote: quote, now: time.Now}
}

// Costs prices this message on each candidate member of pool. The pool is
// Auto: one account, so one payer and one billing class for every candidate.
func (e *Estimator) Costs(ctx context.Context, conversationID seam.OpaqueID, pool routing.Pool, candidates []int, pending routing.PendingInput) routing.CostReport {
	report := routing.CostReport{Candidates: []routing.CandidateCost{}}
	if len(candidates) == 0 {
		report.Why = "no_member_at_or_above_level"
		return report
	}
	account := pool.Members[candidates[0]].Route.AccountID
	var history []seam.UsageAttemptView
	if conversationID != "" {
		all, err := e.usage.RecentConversationAttempts(ctx, conversationID, historyLimit)
		if err != nil {
			report.Why = "usage_log_unreadable"
			return report
		}
		history = completed(all, account)
	}
	sample, err := e.usage.RecentAccountAttempts(ctx, account, accountSample)
	if err != nil {
		report.Why = "usage_log_unreadable"
		return report
	}
	sample = completed(sample, account)
	base, inputs := e.inputs(history, sample)
	inputs.PendingTokens, inputs.PendingSource = pending.Tokens, pending.Source
	report.Inputs = inputs
	if base == nil {
		report.Why = "no_usage_on_this_account"
		return report
	}
	now := e.now()
	for _, i := range candidates {
		report.Candidates = append(report.Candidates, e.candidate(ctx, *base, pool, i, history, inputs, now))
	}
	return report
}

// inputs reads the prefix, the reply that joins it and the expected output.
// base is the newest completed request this candidate set's account made
// (in this conversation when there is one), the attribution a quote copies.
func (e *Estimator) inputs(history, sample []seam.UsageAttemptView) (*seam.UsageAttemptView, routing.CostInputs) {
	in := routing.CostInputs{PrefixSource: "none", ExpectedOutputSource: "none"}
	if len(history) > 0 {
		last := history[0]
		// Only this attempt contributed the prefix. An account sample below
		// supplies output and quote attribution, never a conversation guide.
		a := last.Attribution
		window, source := contextwindow.RecordedGuideWindow(&last)
		in.PrefixRequest = &routing.PrefixRequest{Route: a.SelectedRouteModel, Configured: a.ContextWindowTokens,
			FullInputWindow: a.FullInputWindow, WindowTokens: window, WindowSource: source}
		in.PrefixTokens, in.NewInputTokens, in.ExpectedOutput = *last.Counters.InputTokens, *last.Counters.OutputTokens, *last.Counters.OutputTokens
		in.PrefixSource = "usage_log:last_request_input:" + string(last.Attribution.AttemptID)
		in.ExpectedOutputSource = "conversation_last_output"
		in.WriteTTL = writeTTL(history, "")
		return &last, in
	}
	if len(sample) == 0 {
		return nil, in
	}
	outputs := make([]int64, 0, len(sample))
	for _, v := range sample {
		outputs = append(outputs, *v.Counters.OutputTokens)
	}
	sort.Slice(outputs, func(i, j int) bool { return outputs[i] < outputs[j] })
	in.ExpectedOutput = outputs[len(outputs)/2]
	if len(outputs)%2 == 0 {
		in.ExpectedOutput = (outputs[len(outputs)/2-1] + outputs[len(outputs)/2]) / 2
	}
	in.ExpectedOutputSource = "account_median_of_" + itoa(len(outputs))
	return &sample[0], in
}

// completed keeps finished requests on account whose input and output were
// counted, newest first as read.
func completed(views []seam.UsageAttemptView, account seam.OpaqueID) []seam.UsageAttemptView {
	out := make([]seam.UsageAttemptView, 0, len(views))
	for _, v := range views {
		c := v.Counters
		if v.FinishedAt == nil || c.InputTokens == nil || c.OutputTokens == nil || *c.InputTokens < 0 || *c.OutputTokens < 0 || accountOf(v) != account {
			continue
		}
		out = append(out, v)
	}
	return out
}

func accountOf(v seam.UsageAttemptView) seam.OpaqueID {
	if r := v.Attribution.SelectedRouteModel; r != nil {
		return r.AccountID
	}
	return v.Attribution.SelectedBinding.AccountID
}

func modelOf(v seam.UsageAttemptView) string {
	if r := v.Attribution.SelectedRouteModel; r != nil {
		return r.VendorModelID
	}
	return v.Attribution.SelectedBinding.VendorModelID
}
