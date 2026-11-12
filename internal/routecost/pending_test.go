package routecost

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The message being sent joins the request as uncached input, so every
// candidate is quoted at prefix + reply + message; the receipt inputs say so.
func TestPendingEstimateIsAddedToTheSize(t *testing.T) {
	served := time.Date(2026, 11, 5, 22, 0, 0, 0, time.UTC)
	usage := fakeUsage{conversation: []seam.UsageAttemptView{attempt("opus", served, 36000, 900, 30000)}}
	q := fakeQuoter{asked: map[string]seam.UsageCounters{}}
	e := New(usage, q)
	e.now = func() time.Time { return served.Add(time.Minute) }
	pending := PendingFromContent(seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: strings.Repeat("x", 30000)}}})
	report := e.Costs(context.Background(), "conv", autoPool("opus"), []int{0}, pending)
	in := report.Inputs
	if pending.Tokens < 10000 || in.PendingTokens != pending.Tokens || in.PendingSource != PendingSourceMessage || in.SizeTokens() != 36000+900+pending.Tokens {
		t.Fatalf("inputs = %+v, pending %+v", in, pending)
	}
	if got := *q.asked["opus"].InputTokens; got != 36000+900+pending.Tokens {
		t.Fatalf("quoted at %d input tokens, want %d", got, 36000+900+pending.Tokens)
	}
}

// A conversation with no history is sized at the message, not at 0; a task
// (no conversation id) says its estimate is its prompt with prefix 0.
func TestNewConversationIsSizedAtThePendingEstimate(t *testing.T) {
	served := time.Date(2026, 11, 5, 22, 0, 0, 0, time.UTC)
	q := fakeQuoter{asked: map[string]seam.UsageCounters{}}
	e := New(fakeUsage{account: []seam.UsageAttemptView{attempt("opus", served, 10, 200, 0)}}, q)
	pending := PendingFromTask(strings.Repeat("y", 60000))
	report := e.Costs(context.Background(), "", autoPool("sonnet"), []int{0}, pending)
	if in := report.Inputs; in.PrefixTokens != 0 || in.SizeTokens() != pending.Tokens || pending.Tokens < 20000 || in.PendingSource != PendingSourceTask {
		t.Fatalf("inputs = %+v", in)
	}
	if got := *q.asked["sonnet"].InputTokens; got != pending.Tokens || *q.asked["sonnet"].CacheWriteTokens != 0 {
		t.Fatalf("quoted counters = %+v, want input %d", q.asked["sonnet"], pending.Tokens)
	}
	_ = routing.PendingInput{}
}
