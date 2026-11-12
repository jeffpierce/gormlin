package routecost

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type fakeUsage struct{ conversation, account []seam.UsageAttemptView }

func (f fakeUsage) RecentConversationAttempts(context.Context, seam.OpaqueID, int) ([]seam.UsageAttemptView, error) {
	return f.conversation, nil
}
func (f fakeUsage) RecentAccountAttempts(context.Context, seam.OpaqueID, int) ([]seam.UsageAttemptView, error) {
	return f.account, nil
}

// fakeQuoter records the counters each candidate was priced on and prices
// every model at one cent, except "unpriced".
type fakeQuoter struct{ asked map[string]seam.UsageCounters }

func (q fakeQuoter) Quote(_ context.Context, v seam.UsageAttemptView) (seam.PricingEstimate, string) {
	model := v.Attribution.SelectedRouteModel.VendorModelID
	q.asked[model] = v.Counters
	if model == "unpriced" {
		return seam.PricingEstimate{}, "pricing_rate_missing:cache_read"
	}
	amount := "0.01"
	return seam.PricingEstimate{Amount: &amount}, ""
}

func attempt(model string, at time.Time, input, output, write5m int64) seam.UsageAttemptView {
	v := seam.UsageAttemptView{FinishedAt: &at, EffectAt: &at, Counters: seam.UsageCounters{InputTokens: &input, OutputTokens: &output, CacheWrite5mTokens: &write5m}}
	v.Attribution.AttemptID = seam.OpaqueID("a-" + model)
	v.Attribution.SelectedRouteModel = &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{AccountID: "acct", VendorModelID: model}}
	return v
}

func autoPool(models ...string) routing.Pool {
	pool := routing.Pool{ID: routing.AutoPoolID, Name: routing.AutoPoolName}
	for i, m := range models {
		level := i + 1
		pool.Members = append(pool.Members, routing.Member{Level: &level, Route: seam.RouteModelIntent{AccountID: "acct", VendorModelID: m}})
	}
	return pool
}

// The model that served this conversation within its 5m lifetime reads the
// prefix from cache; another model writes it at the conversation's lifetime;
// once the lifetime has passed, both write. The last reply is new input and
// the expected output. A first message has no prefix and expects the
// account's median output.
func TestCandidatesArePricedOnTheirCacheState(t *testing.T) {
	served := time.Date(2026, 11, 5, 22, 0, 0, 0, time.UTC)
	usage := fakeUsage{conversation: []seam.UsageAttemptView{attempt("opus", served, 36000, 900, 30000)}}
	q := fakeQuoter{asked: map[string]seam.UsageCounters{}}
	e := New(usage, q)
	e.now = func() time.Time { return served.Add(2 * time.Minute) }
	report := e.Costs(context.Background(), "conv", autoPool("sonnet", "opus", "unpriced"), []int{0, 1, 2}, routing.PendingInput{})
	in := report.Inputs
	if in.PrefixTokens != 36000 || in.NewInputTokens != 900 || in.ExpectedOutput != 900 || in.WriteTTL != "5m" || in.ExpectedOutputSource != "conversation_last_output" {
		t.Fatalf("inputs = %+v", in)
	}
	warm, cold := q.asked["opus"], q.asked["sonnet"]
	if *warm.InputTokens != 36900 || *warm.CacheReadTokens != 36000 || *warm.CacheWrite5mTokens != 0 || !report.Candidates[1].Warm || report.Candidates[1].LastServedSeconds != 120 {
		t.Fatalf("warm opus = %+v, candidate %+v", warm, report.Candidates[1])
	}
	if *cold.CacheReadTokens != 0 || *cold.CacheWrite5mTokens != 36000 || *cold.CacheWriteTokens != 36000 || report.Candidates[0].Warm || report.Candidates[0].LastServedSeconds != -1 {
		t.Fatalf("cold sonnet = %+v", cold)
	}
	if c := report.Candidates[2]; c.CostUSD != "" || c.Unpriced != "pricing_rate_missing:cache_read" {
		t.Fatalf("unpriced candidate = %+v", c)
	}
	e.now = func() time.Time { return served.Add(5*time.Minute + time.Second) }
	if report = e.Costs(context.Background(), "conv", autoPool("sonnet", "opus"), []int{0, 1}, routing.PendingInput{}); report.Candidates[1].Warm || *q.asked["opus"].CacheWrite5mTokens != 36000 {
		t.Fatalf("after 5m opus is cold: %+v", q.asked["opus"])
	}
	first := fakeUsage{account: []seam.UsageAttemptView{attempt("opus", served, 10, 300, 0), attempt("opus", served, 10, 100, 0), attempt("opus", served, 10, 200, 0)}}
	report = New(first, q).Costs(context.Background(), "new-conv", autoPool("sonnet"), []int{0}, routing.PendingInput{})
	if in := report.Inputs; in.PrefixTokens != 0 || in.ExpectedOutput != 200 || in.ExpectedOutputSource != "account_median_of_3" || *q.asked["sonnet"].CacheWriteTokens != 0 {
		t.Fatalf("first message inputs = %+v, counters %+v", in, q.asked["sonnet"])
	}
}

// A warm model's cache holds the prefix only as far as its own last request:
// that much is read, and what another model's turn added since is written.
// An OpenAI route's writes carry no lifetime split; its requests never ask for
// one, so they are 30-minute writes, priced by the single cache-write rate.
func TestWarmReadsOnlyTheModelsOwnPrefix(t *testing.T) {
	opusAt := time.Date(2026, 11, 5, 22, 0, 0, 0, time.UTC)
	haiku := attempt("haiku", opusAt.Add(time.Minute), 38000, 300, 1700)
	usage := fakeUsage{conversation: []seam.UsageAttemptView{haiku, attempt("opus", opusAt, 36000, 900, 30000)}}
	q := fakeQuoter{asked: map[string]seam.UsageCounters{}}
	e := New(usage, q)
	e.now = func() time.Time { return opusAt.Add(2 * time.Minute) }
	report := e.Costs(context.Background(), "conv", autoPool("opus"), []int{0}, routing.PendingInput{})
	got, c := q.asked["opus"], report.Candidates[0]
	if !c.Warm || c.CachedTokens != 36000 || *got.CacheReadTokens != 36000 || *got.CacheWriteTokens != 2000 ||
		*got.CacheWrite5mTokens != 2000 || *got.InputTokens != 38300 {
		t.Fatalf("warm opus after a haiku turn: counters %+v, candidate %+v", got, c)
	}
	codex := autoPool("gpt-6.1-terra")
	codex.Members[0].Route.RouteTypeID = "RT-OPENAI-SUBSCRIPTION-APPSERVER"
	terra := attempt("gpt-6.1-terra", opusAt, 20000, 500, 0)
	terra.Counters.CacheWrite5mTokens = nil
	e = New(fakeUsage{conversation: []seam.UsageAttemptView{terra}}, q)
	e.now = func() time.Time { return opusAt.Add(20 * time.Minute) }
	if c = e.Costs(context.Background(), "conv", codex, []int{0}, routing.PendingInput{}).Candidates[0]; !c.Warm || c.TTL != "30m" || *q.asked["gpt-6.1-terra"].CacheReadTokens != 20000 {
		t.Fatalf("codex within 30m: %+v", c)
	}
	e.now = func() time.Time { return opusAt.Add(31 * time.Minute) }
	c = e.Costs(context.Background(), "conv", codex, []int{0}, routing.PendingInput{}).Candidates[0]
	if cold := q.asked["gpt-6.1-terra"]; c.Warm || *cold.CacheWriteTokens != 20000 || cold.CacheWrite5mTokens != nil || cold.CacheWrite1hTokens != nil {
		t.Fatalf("codex after 30m: %+v, counters %+v", c, cold)
	}
}
