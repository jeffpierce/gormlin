package providerhost

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
	"testing"
)

type probeOutcomeSink struct{ scopes []string }

func (s *probeOutcomeSink) Changed(topic seam.StateTopic, scope string, revision int64) {
	if topic == seam.StateTopicProviderProbe {
		s.scopes = append(s.scopes, scope)
	}
}

func TestProbeOutcomeRetainsPendingAndBoundsTerminalHistory(t *testing.T) {
	a := &AccountAdmin{}
	pending := &seam.CompatProbeReport{CommandID: "pending", AccountID: "account", SaveState: "pending"}
	a.retainProbeOutcome(pending)
	for i := 0; i <= retainedProbeOutcomes; i++ {
		a.retainProbeOutcome(&seam.CompatProbeReport{CommandID: seam.OpaqueID(fmt.Sprintf("terminal-%d", i)), AccountID: "account", SaveState: "unsaved"})
	}
	if len(a.probeReports) != retainedProbeOutcomes+1 {
		t.Fatalf("terminal retention not bounded: %d", len(a.probeReports))
	}
	reply, err := a.ReadProviderProbeOutcome(context.Background(), seam.ProviderProbeOutcomeRequest{CommandID: "pending", AccountID: "account"})
	if err != nil || !reply.Available || reply.Report.SaveState != "pending" {
		t.Fatal("pending ownership evicted")
	}
	reply, err = a.ReadProviderProbeOutcome(context.Background(), seam.ProviderProbeOutcomeRequest{CommandID: "pending", AccountID: "other"})
	if err != nil || reply.Available {
		t.Fatal("outcome crossed account identity")
	}
}

func TestProbeOutcomePushAndReadSurviveSettlementBeforeSubscription(t *testing.T) {
	a := &AccountAdmin{}
	report := &seam.CompatProbeReport{CommandID: "command", AccountID: "account", SaveState: "pending", Steps: []seam.CompatProbeStep{{Name: "chat_stream", OK: true}}}
	a.retainProbeOutcome(report)
	report.SaveState = "unsaved"
	report.SaveCause = "publication_not_committed"
	a.retainProbeOutcome(report)
	report.Steps[0].OK = false
	sink := &probeOutcomeSink{}
	a.SetStateChangeSink(sink)
	reply, err := a.ReadProviderProbeOutcome(context.Background(), seam.ProviderProbeOutcomeRequest{CommandID: "command", AccountID: "account"})
	if err != nil || !reply.Available || reply.Report.SaveState != "unsaved" || !reply.Report.Steps[0].OK {
		t.Fatal("settled outcome lost or aliased")
	}
	if len(sink.scopes) != 1 || sink.scopes[0] != "command" {
		t.Fatal("settlement replay lacks exact command scope")
	}
	missing, _ := (&AccountAdmin{}).ReadProviderProbeOutcome(context.Background(), seam.ProviderProbeOutcomeRequest{CommandID: "command", AccountID: "account"})
	if missing.Available || missing.Report != nil {
		t.Fatal("missing history inferred a result")
	}
}

func TestProbeOutcomeDetachesNestedAccountAndAttemptFacts(t *testing.T) {
	a := &AccountAdmin{}
	limit, free, tokens := 12.5, true, int64(7)
	report := &seam.CompatProbeReport{CommandID: "nested", AccountID: "account", SaveState: "pending",
		Account: &seam.CompatAccountView{Label: "original", LimitRemaining: &limit, UsageDaily: &limit,
			UsageWeekly: &limit, UsageMonthly: &limit, IsFreeTier: &free},
		Attempts: []seam.CompatProbeAttempt{{AttemptID: "attempt", Counters: seam.UsageCounters{InputTokens: &tokens}}}}
	a.retainProbeOutcome(report)
	request := seam.ProviderProbeOutcomeRequest{CommandID: "nested", AccountID: "account"}
	first, _ := a.ReadProviderProbeOutcome(context.Background(), request)
	first.Report.Account.Label = "changed"
	*first.Report.Account.LimitRemaining = 999
	*first.Report.Account.UsageDaily, *first.Report.Account.UsageWeekly, *first.Report.Account.UsageMonthly = 999, 999, 999
	*first.Report.Account.IsFreeTier = false
	*first.Report.Attempts[0].Counters.InputTokens = 999
	second, _ := a.ReadProviderProbeOutcome(context.Background(), request)
	account := second.Report.Account
	if account.Label != "original" || *account.LimitRemaining != 12.5 || *account.UsageDaily != 12.5 ||
		*account.UsageWeekly != 12.5 || *account.UsageMonthly != 12.5 || !*account.IsFreeTier ||
		*second.Report.Attempts[0].Counters.InputTokens != 7 {
		t.Fatal("nested report facts alias a prior query")
	}
	if report.Account.Label != "original" || limit != 12.5 || !free || tokens != 7 {
		t.Fatal("query mutated the command-owned observation")
	}
}
