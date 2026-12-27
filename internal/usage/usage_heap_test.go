package usage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"runtime"
	"sort"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Scratch measurement for the ram-usage contract, item D. This file is
// evidence, not product coverage and not merged: it builds a frozen synthetic
// book, runs the two reads the contract targets, logs allocation bytes,
// elapsed time and a stable JSON hash of the business output, and checks
// counts, order and detached returns. Prime runs it on the base revision and
// on the joined fix and diffs the hash lines. No timing or size threshold
// lives here; the numbers are evidence, never a gate.

const heapRows = 3000

var (
	heapBase         = time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	heapWindowStart  = heapBase
	heapWindowEnd    = heapBase.Add(60 * time.Hour)
	heapConversation = seam.OpaqueID("conv-a")
)

// heapLadder pins the conversation reader's ordering rules: generation first,
// dispatch ordinal inside one operation, a clock step back that sequence must
// ignore, and one legacy row with no recorded ordinal that sorts older than
// every sequenced row.
var heapLadder = map[int]struct {
	generation, ordinal int
	operation           string
	minute              int
}{
	2950: {3, 1, "op-ladder-3", 2950},
	2951: {4, 1, "op-ladder-4", 2951},
	2952: {4, 1, "op-ladder-4b", 2952},
	2953: {5, 1, "op-ladder-5", 2953},
	2954: {5, 2, "op-ladder-5", 2954},
	2955: {6, 1, "op-ladder-6", 2700},
	2956: {7, 0, "op-ladder-legacy", 2999},
}

type heapRow struct {
	attemptID      seam.OpaqueID
	conversation   seam.OpaqueID
	account        seam.OpaqueID
	bindingAccount seam.OpaqueID
	purpose        string
	admittedAt     time.Time
}

func TestUsageHeap(t *testing.T) {
	ctx := context.Background()
	s, rows := heapStore(t)

	const latestRuns, captureRuns = 10, 3
	latestID, latestAlloc, latestElapsed, err := heapMeasureLatest(ctx, s, latestRuns)
	if err != nil {
		t.Fatalf("usage-heap: latest conversation attempt: %v", err)
	}
	capture, captureAlloc, captureElapsed, err := heapMeasureCapture(ctx, s, captureRuns)
	if err != nil {
		t.Fatalf("usage-heap: capture summary: %v", err)
	}
	latestMS := float64(latestElapsed) / float64(time.Millisecond)
	captureMS := float64(captureElapsed) / float64(time.Millisecond)
	t.Logf("usage-heap: rows=%d window=%s..%s conversation=%s", len(rows),
		heapWindowStart.Format(time.RFC3339), heapWindowEnd.Format(time.RFC3339), heapConversation)
	t.Logf("usage-heap: latest_conversation_attempt runs=%d alloc_total=%d alloc_per_run=%d elapsed_total_ms=%.2f elapsed_per_run_ms=%.2f id=%s",
		latestRuns, latestAlloc, latestAlloc/uint64(latestRuns), latestMS, latestMS/float64(latestRuns), latestID)
	t.Logf("usage-heap: capture_summary runs=%d alloc_total=%d alloc_per_run=%d elapsed_total_ms=%.2f elapsed_per_run_ms=%.2f",
		captureRuns, captureAlloc, captureAlloc/uint64(captureRuns), captureMS, captureMS/float64(captureRuns))

	summary := capture.Summary
	if len(capture.Attempts) != heapRows {
		t.Errorf("usage-heap: capture attempts=%d want=%d", len(capture.Attempts), heapRows)
	}
	if len(summary.Attempts) != 100 || summary.NextCursor == "" {
		t.Errorf("usage-heap: page rows=%d cursor=%q want 100 and a cursor", len(summary.Attempts), summary.NextCursor)
	}
	if summary.Totals.Attempts != heapRows {
		t.Errorf("usage-heap: totals attempts=%d want=%d", summary.Totals.Attempts, heapRows)
	}
	if got := heapBucketAttempts(summary.Buckets); got != heapRows {
		t.Errorf("usage-heap: buckets attempts=%d want=%d", got, heapRows)
	}
	for _, axis := range []struct {
		name   string
		groups []seam.UsageGroup
	}{
		{"providers", summary.Providers}, {"agents", summary.Agents},
		{"sessions", summary.Sessions}, {"lanes", summary.Lanes},
	} {
		total := 0
		for _, group := range axis.groups {
			if got := heapBucketAttempts(group.Buckets); got != group.Totals.Attempts {
				t.Errorf("usage-heap: %s group %q buckets=%d totals=%d", axis.name, group.ID, got, group.Totals.Attempts)
			}
			total += group.Totals.Attempts
		}
		if total != heapRows {
			t.Errorf("usage-heap: %s attempts=%d want=%d", axis.name, total, heapRows)
		}
	}
	if len(summary.Allowances) == 0 {
		t.Errorf("usage-heap: no allowance accounts; the subscription rows were not read")
	}
	for _, allowance := range summary.Allowances {
		if allowance.Allowance == nil || allowance.AccountLabel == "" {
			t.Errorf("usage-heap: allowance account %q label=%q allowance=%v", allowance.AccountID, allowance.AccountLabel, allowance.Allowance)
		}
	}
	t.Logf("usage-heap: capture counts attempts=%d page=%d buckets=%d providers=%d agents=%d sessions=%d lanes=%d allowances=%d",
		summary.Totals.Attempts, len(summary.Attempts), len(summary.Buckets), len(summary.Providers),
		len(summary.Agents), len(summary.Sessions), len(summary.Lanes), len(summary.Allowances))

	summarySHA := heapHash(t, heapSummaryJSON(t, capture))
	attemptsJSON, err := json.Marshal(capture.Attempts)
	if err != nil {
		t.Fatalf("usage-heap: marshal capture attempts: %v", err)
	}
	attemptsSHA := heapHash(t, attemptsJSON)
	t.Logf("usage-heap: capture.summary sha256=%s", summarySHA)
	t.Logf("usage-heap: capture.attempts sha256=%s count=%d", attemptsSHA, len(capture.Attempts))

	latest, err := s.LatestConversationAttempt(ctx, heapConversation)
	if err != nil || latest == nil {
		t.Fatalf("usage-heap: latest view: %v", err)
	}
	latestJSON, err := json.Marshal(*latest)
	if err != nil {
		t.Fatalf("usage-heap: marshal latest view: %v", err)
	}
	t.Logf("usage-heap: latest view sha256=%s id=%s", heapHash(t, latestJSON), latest.Attribution.AttemptID)

	again, err := s.CaptureSummary(ctx, heapSummaryRequest())
	if err != nil {
		t.Fatalf("usage-heap: repeat capture: %v", err)
	}
	againAttempts, err := json.Marshal(again.Attempts)
	if err != nil {
		t.Fatalf("usage-heap: marshal repeat attempts: %v", err)
	}
	if got := heapHash(t, heapSummaryJSON(t, again)); got != summarySHA {
		t.Errorf("usage-heap: summary capture is not deterministic: %s != %s", got, summarySHA)
	}
	if got := heapHash(t, againAttempts); got != attemptsSHA {
		t.Errorf("usage-heap: capture attempts are not deterministic: %s != %s", got, attemptsSHA)
	}

	wantPrefix := []seam.OpaqueID{
		"attempt-2955", "attempt-2954", "attempt-2953",
		"attempt-2952", "attempt-2951", "attempt-2950",
	}
	recent, err := s.RecentConversationAttempts(ctx, heapConversation, len(wantPrefix))
	if err != nil {
		t.Fatalf("usage-heap: recent conversation attempts: %v", err)
	}
	if len(recent) != len(wantPrefix) {
		t.Errorf("usage-heap: recent conversation rows=%d want=%d", len(recent), len(wantPrefix))
	}
	for i := 0; i < len(recent) && i < len(wantPrefix); i++ {
		if got := recent[i].Attribution.AttemptID; got != wantPrefix[i] {
			t.Errorf("usage-heap: recent conversation row %d=%s want=%s", i, got, wantPrefix[i])
		}
	}
	if latest.Attribution.AttemptID != wantPrefix[0] {
		t.Errorf("usage-heap: latest=%s want=%s", latest.Attribution.AttemptID, wantPrefix[0])
	}
	wantCount := 0
	for _, row := range rows {
		if row.conversation == heapConversation && row.purpose == "" {
			wantCount++
		}
	}
	all, err := s.RecentConversationAttempts(ctx, heapConversation, heapRows+1)
	if err != nil {
		t.Fatalf("usage-heap: full conversation list: %v", err)
	}
	if len(all) != wantCount {
		t.Errorf("usage-heap: conversation rows=%d want=%d", len(all), wantCount)
	}
	legacy := seam.OpaqueID("attempt-2956")
	if len(all) > 0 && all[len(all)-1].Attribution.AttemptID != legacy {
		t.Errorf("usage-heap: legacy row last=%s want=%s", all[len(all)-1].Attribution.AttemptID, legacy)
	}
	t.Logf("usage-heap: conversation rows=%d sequenced_prefix=%v legacy_last=%s", len(all), wantPrefix, legacy)

	// The expected account order is derived from the fixture rows with the
	// reader's stated rule (admission newest first, ties by id descending,
	// compaction left out), not typed by hand.
	wantAccount := heapExpectedAccount(rows, "acct-1", 6)
	onAccount, err := s.RecentAccountAttempts(ctx, "acct-1", len(wantAccount))
	if err != nil {
		t.Fatalf("usage-heap: recent account attempts: %v", err)
	}
	if len(onAccount) != len(wantAccount) {
		t.Errorf("usage-heap: recent account rows=%d want=%d", len(onAccount), len(wantAccount))
	}
	for i := 0; i < len(onAccount) && i < len(wantAccount); i++ {
		if got := onAccount[i].Attribution.AttemptID; got != wantAccount[i] {
			t.Errorf("usage-heap: recent account row %d=%s want=%s", i, got, wantAccount[i])
		}
	}
	labels, generations := map[string]bool{}, map[int]bool{}
	for _, view := range onAccount {
		labels[view.Attribution.Metadata.AccountLabel] = true
		generations[view.Attribution.SelectedBinding.RouteGeneration] = true
	}
	precedence := false
	for _, row := range rows {
		if row.account != row.bindingAccount {
			precedence = true
			break
		}
	}
	if !precedence {
		t.Errorf("usage-heap: route-model account precedence is not exercised by the data")
	}
	t.Logf("usage-heap: account acct-1 newest=%v labels=%d route_generations=%d", wantAccount, len(labels), len(generations))

	heapCheckDetached(t, s)
}

// heapExpectedAccount lists the n newest non-compaction attempts whose
// effective account (route model first) is account, from the fixture rows.
func heapExpectedAccount(rows []heapRow, account seam.OpaqueID, n int) []seam.OpaqueID {
	var on []heapRow
	for _, row := range rows {
		if row.account == account && row.purpose == "" {
			on = append(on, row)
		}
	}
	sort.Slice(on, func(i, j int) bool {
		if !on[i].admittedAt.Equal(on[j].admittedAt) {
			return on[i].admittedAt.After(on[j].admittedAt)
		}
		return on[i].attemptID > on[j].attemptID
	})
	if len(on) > n {
		on = on[:n]
	}
	ids := make([]seam.OpaqueID, len(on))
	for i, row := range on {
		ids[i] = row.attemptID
	}
	return ids
}

func heapStore(t *testing.T) (*Store, []heapRow) {
	t.Helper()
	s := &Store{log: slog.New(slog.DiscardHandler), attempts: newBook()}
	rows := make([]heapRow, 0, heapRows)
	for i := 0; i < heapRows; i++ {
		view, row := heapAttempt(i)
		s.attempts.put(attemptState{view: view})
		rows = append(rows, row)
	}
	return s, rows
}

func heapAttempt(i int) (seam.UsageAttemptView, heapRow) {
	id := seam.OpaqueID(fmt.Sprintf("attempt-%04d", i))
	conversation := seam.OpaqueID(fmt.Sprintf("conv-%c", 'a'+rune(i%5)))
	vendor := []string{"openai", "anthropic", "ollama", "google"}[i%4]
	account := []seam.OpaqueID{"acct-1", "acct-2", "acct-3"}[i%3]
	label := []string{"Primary", "Primary (team)", "Overflow"}[(i/3)%3]
	if i%3 == 1 {
		label = "Work"
	} else if i%3 == 2 {
		label = "Personal"
	}
	class, lane := "metered-api", "lane-"+vendor
	if i%13 == 0 {
		class = "subscription-plan"
	}
	binding := seam.BindingCoordinate{
		ModelBindingID:  seam.OpaqueID("binding-" + vendor),
		AccountID:       account,
		RouteInstanceID: seam.OpaqueID("route-" + vendor),
		RouteTypeID:     seam.OpaqueID(vendor + "-chat"),
		RouteGeneration: 1 + (i/3)%3,
		VendorModelID:   []string{"gpt-6-luna", "claude-duet", "llama-4", "gemini-3"}[i%4],
		ExecutionMode:   seam.ExecutionModeOrdinary,
	}
	metadata := seam.UsageBindingMetadata{
		VendorID: vendor, AccountLabel: label, BillingLaneID: lane,
		IntendedClass: class, ConfiguredAuthSource: "config",
	}
	purpose := ""
	if i%37 == 0 {
		purpose = "context_compaction"
	}
	generation, ordinal, operation := 1+i%2, 1+i%4, seam.OpaqueID("op-"+string(id))
	admitted := heapBase.Add(time.Duration(i) * time.Minute)
	if step, ok := heapLadder[i]; ok {
		conversation, purpose = heapConversation, ""
		generation, ordinal, operation = step.generation, step.ordinal, seam.OpaqueID(step.operation)
		admitted = heapBase.Add(time.Duration(step.minute) * time.Minute)
	}
	// Admission-time tie cluster: the account reader must break the tie by
	// attempt id, descending, while the conversation reader uses sequence.
	if i == 2985 || i == 2988 || i == 2991 {
		admitted = heapBase.Add(heapRows * time.Minute)
	}
	// Two otherwise identical buckets whose account labels differ only in
	// bytes JSON cannot encode: the JSON bucket key must still merge them.
	if i == 1200 || i == 1203 {
		binding = seam.BindingCoordinate{
			ModelBindingID: "binding-collide", AccountID: "acct-1", RouteInstanceID: "route-collide",
			RouteTypeID: "chat-collide", RouteGeneration: 2, VendorModelID: "model-collide",
			ExecutionMode: seam.ExecutionModeOrdinary,
		}
		metadata = seam.UsageBindingMetadata{
			VendorID: "ollama", AccountLabel: "Bad-\xff", BillingLaneID: "lane-collide",
			IntendedClass: "metered-api", ConfiguredAuthSource: "config",
		}
		if i == 1203 {
			metadata.AccountLabel = "Bad-\xfe"
		}
		account = "acct-1"
	}
	var routeModel *seam.RouteModelCoordinate
	if i%11 == 0 {
		routeModel = &seam.RouteModelCoordinate{
			RouteModelIntent: seam.RouteModelIntent{
				AccountID: "acct-3", RouteInstanceID: binding.RouteInstanceID,
				RouteTypeID: binding.RouteTypeID, RouteGeneration: binding.RouteGeneration,
				CredentialReference:  seam.CredentialReferenceID(fmt.Sprintf("cred-%d", i%4)),
				CredentialGeneration: int64(1 + i%5), ConfigurationRevision: uint64(1 + i%7),
				BillingLaneID: seam.OpaqueID(metadata.BillingLaneID), VendorModelID: binding.VendorModelID,
				ExecutionMode: seam.ExecutionModeOrdinary,
			},
			ObservationAt: admitted,
		}
		account = routeModel.AccountID
	}
	observed := admitted.Add(90 * time.Second)
	dispatched := admitted.Add(time.Second)
	finished := observed.Add(30 * time.Second)
	observation := &seam.UsageObservation{
		Source: "provider", SourceKey: "key-" + string(id), Scope: "request_cumulative",
		Counters: heapCounters(i), Last: heapLast(i), RawFacts: json.RawMessage(`{"input_tokens":1}`),
		ObservedAt: observed, EvidenceClass: "provider_reported", Complete: true,
	}
	if class == "subscription-plan" {
		observation.Allowance = &seam.Allowance{
			FiveHour: &seam.AllowanceWindow{Utilization: 0.42, Status: "ok"}, RepresentativeClaim: "five_hour",
		}
	}
	view := seam.UsageAttemptView{
		Attribution: seam.UsageAttribution{
			Purpose: purpose, ReplyMaxTokens: 4096, ContextWindowTokens: heapInt64(200000),
			FullInputWindow: i%5 == 0, AttemptID: id, OperationID: operation,
			TraceID: seam.OpaqueID("trace-" + string(id)), ConversationID: conversation,
			Generation: generation, DispatchOrdinal: ordinal,
			StandingAgentID: seam.OpaqueID(fmt.Sprintf("agent-%d", i%2)),
			RequestedBinding: binding, SelectedBinding: binding, SelectedRouteModel: routeModel,
			Metadata: metadata, CredentialReferenceID: seam.CredentialReferenceID(fmt.Sprintf("cred-%d", i%4)),
			CredentialGeneration: int64(1 + i%5), CredentialSource: "config",
			AuthEvidenceClass: "exact", ConfigRevision: seam.ConfigRevisionString(fmt.Sprintf("%d", 1+i%7)),
			AdmittedAt: admitted,
		},
		EffectAt: &dispatched, DispatchedAt: &dispatched, FinishedAt: &finished,
		Outcome: "succeeded", Coverage: "complete", Counters: heapCounters(i),
		EvidenceCount: 1, FirstEvidenceID: id, LatestEvidenceID: id, LastSource: "provider",
		LastObservedAt: &observed, UsageEvidenceClass: "provider_reported",
		ProviderSession: &seam.ProviderSession{ProviderSessionID: "session-" + string(id)},
		LastObservation: observation,
	}
	return view, heapRow{
		attemptID: id, conversation: conversation, account: account,
		bindingAccount: binding.AccountID, purpose: purpose, admittedAt: admitted,
	}
}

func heapCounters(i int) seam.UsageCounters {
	n := int64(i)
	return seam.UsageCounters{
		InputTokens:        heapInt64(1000 + n),
		OutputTokens:       heapInt64(200 + n%50),
		CacheReadTokens:    heapInt64(10 + 10*n%900),
		CacheWriteTokens:   heapInt64(n % 7),
		CacheWrite5mTokens: heapInt64(n % 3),
		CacheWrite1hTokens: heapInt64(n % 2),
		ReasoningTokens:    heapInt64(n % 11),
		TotalTokens:        heapInt64(1200 + n),
	}
}

func heapLast(i int) *seam.UsageCounters {
	last := heapCounters(i)
	return &last
}

func heapInt64(v int64) *int64 { return &v }

func heapSummaryRequest() seam.UsageSummaryRequest {
	start, end := heapWindowStart, heapWindowEnd
	return seam.UsageSummaryRequest{WindowStart: &start, WindowEnd: &end, Limit: 100}
}

func heapMeasureLatest(ctx context.Context, s *Store, runs int) (seam.OpaqueID, uint64, time.Duration, error) {
	if _, err := s.LatestConversationAttempt(ctx, heapConversation); err != nil {
		return "", 0, 0, err
	}
	var id seam.OpaqueID
	alloc, elapsed, err := heapMeasure(runs, func() error {
		view, err := s.LatestConversationAttempt(ctx, heapConversation)
		if err != nil {
			return err
		}
		if view == nil {
			return fmt.Errorf("no attempt for %s", heapConversation)
		}
		id = view.Attribution.AttemptID
		return nil
	})
	return id, alloc, elapsed, err
}

func heapMeasureCapture(ctx context.Context, s *Store, runs int) (seam.UsageSummaryCapture, uint64, time.Duration, error) {
	req := heapSummaryRequest()
	var capture seam.UsageSummaryCapture
	if _, err := s.CaptureSummary(ctx, req); err != nil {
		return capture, 0, 0, err
	}
	alloc, elapsed, err := heapMeasure(runs, func() error {
		next, err := s.CaptureSummary(ctx, req)
		if err != nil {
			return err
		}
		capture = next
		return nil
	})
	return capture, alloc, elapsed, err
}

func heapMeasure(runs int, run func() error) (uint64, time.Duration, error) {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	started := time.Now()
	for n := 0; n < runs; n++ {
		if err := run(); err != nil {
			return 0, 0, err
		}
	}
	elapsed := time.Since(started)
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc, elapsed, nil
}

func heapSummaryJSON(t *testing.T, capture seam.UsageSummaryCapture) []byte {
	t.Helper()
	summary := capture.Summary
	summary.AsOf = time.Time{}
	summary.Live.AsOf = time.Time{}
	summary.Revision = ""
	raw, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("usage-heap: marshal summary: %v", err)
	}
	return raw
}

func heapHash(t *testing.T, raw []byte) string {
	t.Helper()
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func heapBucketAttempts(buckets []seam.UsageBucket) int {
	total := 0
	for _, bucket := range buckets {
		total += bucket.Totals.Attempts
	}
	return total
}

// heapCheckDetached proves both recent readers hand back data the caller owns:
// mutating a returned view, its counters or anything they point at must not
// reach the next read. It runs outside the measurement on purpose.
func heapCheckDetached(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	latest, err := s.LatestConversationAttempt(ctx, heapConversation)
	if err != nil || latest == nil {
		t.Fatalf("usage-heap: latest read for detachment: %v", err)
	}
	latestID, latestInput := latest.Attribution.AttemptID, *latest.Counters.InputTokens
	latest.Counters.InputTokens = heapInt64(-1)
	latest.Counters.OutputTokens = nil
	latest.LastObservation.Counters.CacheReadTokens = nil
	latest.Attribution.SelectedBinding.AccountID = "mutated"
	reread, err := s.LatestConversationAttempt(ctx, heapConversation)
	if err != nil || reread == nil {
		t.Fatalf("usage-heap: latest reread: %v", err)
	}
	if reread.Attribution.AttemptID != latestID || reread.Attribution.SelectedBinding.AccountID == "mutated" ||
		reread.Counters.OutputTokens == nil || reread.LastObservation == nil ||
		reread.LastObservation.Counters.CacheReadTokens == nil || *reread.Counters.InputTokens != latestInput {
		t.Errorf("usage-heap: LatestConversationAttempt shares store-owned data")
	}

	recent, err := s.RecentConversationAttempts(ctx, heapConversation, 6)
	if err != nil || len(recent) == 0 {
		t.Fatalf("usage-heap: recent conversation read for detachment: %v", err)
	}
	recentID, recentInput := recent[0].Attribution.AttemptID, *recent[0].Counters.InputTokens
	recent[0].Counters.InputTokens = heapInt64(-2)
	recent[0].LastObservation.Counters.OutputTokens = nil
	recentAgain, err := s.RecentConversationAttempts(ctx, heapConversation, 6)
	if err != nil || len(recentAgain) == 0 {
		t.Fatalf("usage-heap: recent conversation reread: %v", err)
	}
	if recentAgain[0].Attribution.AttemptID != recentID || recentAgain[0].LastObservation == nil ||
		recentAgain[0].LastObservation.Counters.OutputTokens == nil || *recentAgain[0].Counters.InputTokens != recentInput {
		t.Errorf("usage-heap: RecentConversationAttempts shares store-owned data")
	}

	account, err := s.RecentAccountAttempts(ctx, "acct-1", 6)
	if err != nil || len(account) == 0 {
		t.Fatalf("usage-heap: recent account read for detachment: %v", err)
	}
	accountID := account[0].Attribution.AttemptID
	account[0].Counters.InputTokens = heapInt64(-3)
	account[0].Counters.CacheReadTokens = nil
	accountAgain, err := s.RecentAccountAttempts(ctx, "acct-1", 6)
	if err != nil || len(accountAgain) == 0 {
		t.Fatalf("usage-heap: recent account reread: %v", err)
	}
	if accountAgain[0].Attribution.AttemptID != accountID || accountAgain[0].Counters.CacheReadTokens == nil ||
		*accountAgain[0].Counters.InputTokens == -3 {
		t.Errorf("usage-heap: RecentAccountAttempts shares store-owned data")
	}
	t.Logf("usage-heap: detached recent reads hold for conversation and account")
}
