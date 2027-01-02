package message

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/routecost"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// guideAutoUsage is the usage log as Auto's cost choice reads it: one short
// conversation whose last completed request ran on the large model carrying
// the full operating guide.
type guideAutoUsage struct {
	history []seam.UsageAttemptView
	account []seam.UsageAttemptView
}

func (u *guideAutoUsage) RecentConversationAttempts(context.Context, seam.OpaqueID, int) ([]seam.UsageAttemptView, error) {
	return u.history, nil
}

func (u *guideAutoUsage) RecentAccountAttempts(context.Context, seam.OpaqueID, int) ([]seam.UsageAttemptView, error) {
	return u.account, nil
}

// guideAutoQuote prices each Auto member by its model id: the 4,096-token
// runner is cheaper than the large model, so only an exclusion keeps Auto from
// picking it.
type guideAutoQuote struct {
	amount map[string]string
	quoted map[string]int64
}

func (q guideAutoQuote) Quote(_ context.Context, view seam.UsageAttemptView) (seam.PricingEstimate, string) {
	model := view.Attribution.SelectedRouteModel.VendorModelID
	q.quoted[model] = *view.Counters.InputTokens
	amount := q.amount[model]
	return seam.PricingEstimate{Amount: &amount}, ""
}

// Auto's candidate fit check passes every candidate the conversation's last
// historical request size. When that request ran on the large model carrying
// the full operating guide, its size is the full-guide request; the same
// check then drops a 4,096-token runner whose own request would carry the
// prefix guide and fit comfortably, so the cheaper runner leaves the price
// comparison before Auto can choose it. The sizes here come from the
// production pieces (candidateWindows, PickPriced, routecost.Estimator and the
// contextplan projection with withStandingWindow), not hand-picked numbers.
func TestAutoCandidateWindowsCountsRunnerGuidePrefixNotOldFullGuide(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	const (
		bigModel     = "claude-large"
		runnerModel  = "qwen3-4k-runner"
		bigWindow    = int64(262144)
		runnerWindow = int64(4096)
		runnerMember = 1
	)
	autoRoute := seam.RouteModelIntent{
		AccountID: "acct-1", RouteInstanceID: "route-1", RouteTypeID: "RT-ANTHROPIC-HTTP",
		RouteGeneration: 1, CredentialReference: "cred-ref-1", CredentialGeneration: 2,
		ConfigurationRevision: 7, BillingLaneID: "lane-1", ExecutionMode: seam.ExecutionModeOrdinary,
		PoolID: seam.AutoPoolID,
	}
	member := func(model string, level int) routing.Member {
		route := autoRoute
		route.PoolID, route.VendorModelID = "", model
		return routing.Member{Route: route, Level: routing.LevelPtr(level)}
	}
	pool := routing.Pool{ID: seam.AutoPoolID, Name: routing.AutoPoolName,
		Members: []routing.Member{member(bigModel, 1), member(runnerModel, 0)}}

	revision := seam.ConfigRevisionString("rev-1")
	general := seam.GeneralSettings{ContextCompaction: seam.DefaultContextCompactionSettings()}
	a := &Authority{log: slog.New(slog.NewJSONHandler(&continuationLog{}, nil))}
	a.readRouteModelChoice = func(_ context.Context, _ seam.ConfigRevision, route seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		return seam.RouteModelCoordinate{RouteModelIntent: route, ObservationAt: at}, seam.UsageBindingMetadata{}, nil
	}
	a.readModelWindow = func(_ context.Context, c seam.RouteModelCoordinate) (*seam.UsageModelWindow, string) {
		limit := bigWindow
		if c.VendorModelID == runnerModel {
			limit = runnerWindow
		}
		return &seam.UsageModelWindow{VendorModelID: c.VendorModelID, InputTokenLimit: limit}, ""
	}

	cmd := newTestCommand("conversation-1", "head-1", 2)
	cmd.RouteModel = &autoRoute
	answer := seam.TextContent("an answer")
	history := seam.Transcript{
		Conversation: seam.Conversation{ConversationID: cmd.ConversationID, HeadID: cmd.ConversationHeadID, Generation: 2},
		Entries: []seam.TranscriptEntry{
			{ConversationGeneration: 1, MessageID: "message-1", Input: seam.TextContent("a question"),
				Response: &answer, Outcome: seam.OutcomeCompleted, CreatedAt: at},
			{ConversationGeneration: 2, MessageID: "message-2", Input: seam.TextContent("hello"),
				Outcome: seam.OutcomeCompleted, CreatedAt: at},
		},
	}
	bindingFor := func(model string) seam.BindingCoordinate {
		return seam.BindingCoordinate{AccountID: autoRoute.AccountID, RouteInstanceID: autoRoute.RouteInstanceID,
			RouteTypeID: autoRoute.RouteTypeID, RouteGeneration: autoRoute.RouteGeneration,
			VendorModelID: model, ExecutionMode: seam.ExecutionModeOrdinary}
	}
	// The last historical request ran on the large model, which carries the
	// whole operating guide; its production estimate is the usage log's input.
	oldFullGuideTokens := contextplan.Estimate(withStandingWindow(
		seam.DispatchRequest{Command: cmd, Binding: bindingFor(bigModel), History: history}, bigWindow))
	// The runner's own request carries the prefix guide for its 4,096-token
	// window; this is the size preparation would count for that candidate.
	runnerProjected := contextplan.Estimate(withStandingWindow(
		seam.DispatchRequest{Command: cmd, Binding: bindingFor(runnerModel), History: history}, runnerWindow))
	policy := contextbudget.FromSettings(&general.ContextCompaction)
	runnerBudget := policy.ForWindow(runnerWindow)

	replyTokens := int64(24)
	attempt := seam.UsageAttemptView{
		Attribution: seam.UsageAttribution{
			ConversationID: cmd.ConversationID, AttemptID: "attempt-old-full-guide",
			SelectedRouteModel: &seam.RouteModelCoordinate{RouteModelIntent: member(bigModel, 1).Route, ObservationAt: at},
			AdmittedAt:         at,
		},
		Outcome: string(seam.OutcomeCompleted), EffectAt: &at, DispatchedAt: &at, FinishedAt: &at,
		Counters: seam.UsageCounters{InputTokens: &oldFullGuideTokens, OutputTokens: &replyTokens},
	}
	pick := func(t *testing.T, last seam.UsageAttemptView, input seam.Content) routing.Decision {
		t.Helper()
		quoted := map[string]int64{}
		costs := routecost.New(
			&guideAutoUsage{history: []seam.UsageAttemptView{last}, account: []seam.UsageAttemptView{attempt}},
			guideAutoQuote{amount: map[string]string{bigModel: "0.10", runnerModel: "0.01"}, quoted: quoted})
		windows := a.candidateWindows(ctx, &cmd, revision, general, pool, a.log)
		decision, err := routing.PickPriced(ctx, pool, 0, "", 0, nil, routing.Priced{
			Costs: costs, ConversationID: cmd.ConversationID,
			Pending: routecost.PendingFromContent(input), Windows: windows,
		})
		if err != nil || decision.Cost == nil || len(decision.Cost.Candidates) != len(pool.Members) {
			t.Fatalf("Auto pick: %+v, err=%v", decision, err)
		}
		want := *last.Counters.InputTokens + *last.Counters.OutputTokens + routecost.PendingFromContent(input).Tokens
		if decision.Cost.Inputs.SizeTokens() != want || quoted[runnerModel] != want || quoted[bigModel] != want {
			t.Fatalf("price input changed: want %d, report %d, quoted %v", want, decision.Cost.Inputs.SizeTokens(), quoted)
		}
		return decision
	}
	decision := pick(t, attempt, cmd.Input)
	report := *decision.Cost
	oldSize := report.Inputs.SizeTokens()
	t.Logf("Auto report: prefix=%d (%s) reply=%d pending=%d size=%d; old full-guide estimate=%d; runner projected=%d, runner usable=%d; candidates=%s",
		report.Inputs.PrefixTokens, report.Inputs.PrefixSource, report.Inputs.NewInputTokens,
		report.Inputs.PendingTokens, oldSize, oldFullGuideTokens, runnerProjected,
		runnerBudget.UsableTokens, report.CandidatesText())

	if !policy.AutoSummarize(runnerBudget, oldSize) {
		t.Fatalf("test premise: old request size %d is below the runner's compaction threshold at %d usable",
			oldSize, runnerBudget.UsableTokens)
	}
	if policy.AutoSummarize(runnerBudget, runnerProjected) {
		t.Fatalf("test premise: the runner's projected request %d forces compaction at %d usable",
			runnerProjected, runnerBudget.UsableTokens)
	}
	var runner *routing.CandidateCost
	for i := range report.Candidates {
		if report.Candidates[i].Member == runnerMember {
			runner = &report.Candidates[i]
		}
	}
	if runner == nil {
		t.Fatalf("runner member %d missing from Auto's cost report: %s", runnerMember, report.CandidatesText())
	}
	if runner.WindowTokens != runnerWindow {
		t.Fatalf("runner window resolved to %d, want %d", runner.WindowTokens, runnerWindow)
	}
	if runner.Dropped != "" {
		t.Fatalf("Auto dropped the %d-token runner as %q because the candidate check used the old full-guide request size %d against its %d-token usable budget; "+
			"the runner carries the prefix guide and its own projected request is %d tokens, which fits. report=%s",
			runnerWindow, runner.Dropped, oldSize, runnerBudget.UsableTokens, runnerProjected, report.CandidatesText())
	}
	if decision.Chosen != runnerMember {
		t.Fatalf("Auto chose member %d instead of the cheaper %d-token runner: report=%s",
			decision.Chosen, runnerWindow, report.CandidatesText())
	}
	adjust := runner.GuideAdjustTokens
	// Standing and whole-request bytes round independently (at most one token).
	if diff := oldFullGuideTokens + adjust - runnerProjected; diff < -1 || diff > 1 || report.Candidates[0].GuideAdjustTokens != 0 {
		t.Fatalf("expected only the runner's guide delta: %s", report.CandidatesText())
	}
	t.Logf("Auto runner fit=%d (guide adjustment=%d), both quoted at %d", oldSize+adjust, adjust, oldSize)

	t.Run("pending input still forces compaction", func(t *testing.T) {
		d := pick(t, attempt, seam.TextContent(strings.Repeat("abc", int(runnerBudget.UsableTokens))))
		if c := d.Cost.Candidates[runnerMember]; c.GuideAdjustTokens != adjust || c.Dropped != routing.DroppedWouldForceCompaction {
			t.Fatalf("pending pressure lost: %+v", c)
		}
	})
	t.Run("retained small window beats refreshed large inventory", func(t *testing.T) {
		last := attempt
		last.Attribution.ModelWindow = &seam.UsageModelWindow{VendorModelID: bigModel, InputTokenLimit: runnerWindow,
			ObservationID: "retained", ObservedAt: &at}
		d := pick(t, last, cmd.Input)
		if c := d.Cost.Candidates[runnerMember]; c.GuideAdjustTokens != 0 || c.Dropped != routing.DroppedWouldForceCompaction {
			t.Fatalf("count already included a short guide; genuine pressure lost: %+v", c)
		}
		if c := d.Cost.Candidates[0]; c.GuideAdjustTokens != -adjust {
			t.Fatalf("full guide not restored for the larger window: %+v", c)
		}
	})
	t.Run("historical configured cap survives a settings change", func(t *testing.T) {
		last := attempt
		limit := runnerWindow
		last.Attribution.ContextWindowTokens = &limit
		d := pick(t, last, cmd.Input)
		if c := d.Cost.Candidates[runnerMember]; c.GuideAdjustTokens != 0 || c.Dropped != routing.DroppedWouldForceCompaction {
			t.Fatalf("lost the historical cap: %+v", c)
		}
	})
	t.Run("request window beats retained large inventory", func(t *testing.T) {
		last := attempt
		last.Attribution.ModelWindow = &seam.UsageModelWindow{VendorModelID: bigModel, InputTokenLimit: bigWindow,
			ObservationID: "retained", ObservedAt: &at}
		limit := runnerWindow
		last.LastObservation = &seam.UsageObservation{ContextWindow: &seam.ContextWindowEvidence{
			PlannedTokens: &limit, DecisionSource: seam.ContextWindowDecisionMemoryCapped}}
		d := pick(t, last, cmd.Input)
		if c := d.Cost.Candidates[runnerMember]; c.GuideAdjustTokens != 0 || c.Dropped != routing.DroppedWouldForceCompaction {
			t.Fatalf("lost the request-specific window: %+v", c)
		}
	})
	t.Run("unknown source never invents a discount", func(t *testing.T) {
		read := a.readModelWindow
		defer func() { a.readModelWindow = read }()
		a.readModelWindow = func(ctx context.Context, route seam.RouteModelCoordinate) (*seam.UsageModelWindow, string) {
			if route.VendorModelID == bigModel {
				return nil, "route_inventory_stale"
			}
			return read(ctx, route)
		}
		d := pick(t, attempt, cmd.Input)
		if c := d.Cost.Candidates[runnerMember]; c.GuideAdjustTokens != 0 || c.Dropped != routing.DroppedWouldForceCompaction {
			t.Fatalf("no evidence of a full guide: %+v", c)
		}
	})
	t.Run("unknown target stays in the comparison", func(t *testing.T) {
		read := a.readRouteModelChoice
		defer func() { a.readRouteModelChoice = read }()
		a.readRouteModelChoice = nil
		d := pick(t, attempt, cmd.Input)
		if c := d.Cost.Candidates[runnerMember]; c.WindowUnknown == "" || c.Dropped != "" || d.Chosen != runnerMember {
			t.Fatalf("unexpected unknown-window decision: %+v", c)
		}
	})
}
