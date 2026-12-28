// Usage history for the hosted RAM pilot: usage/<YYYY-MM>.jsonl, invented lines
// shaped like a real host's, replayed at boot by internal/usage/store.go.

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

const (
	usageRequests      = 178905
	usageToday         = 9951
	usagePastDays      = 50
	usageConversations = 5137
	usageIDBase        = 1000000
	// The plan billing period is today and the ten days before it.
	usageRecentDays  = 11
	usageTodayGroups = 368
	usagePlanGroups  = 242
	usagePlanToday   = 2481
	usagePlanDay     = 644
	usagePlanAgents  = 4
	usagePlanRoute   = 3
	usageOtherGroups = usageTodayGroups - usagePlanGroups
)

// usageAgents are the standing agents; the plan account's four come first.
var usageAgents = []string{"agent:prime:main", "agent:gormwright:main", "agent:luna:main", "agent:gormlin:assistant",
	"agent:integrator:main", "agent:critic:main", "agent:runner:main"}

// usageOtherRoutes cycle the Anthropic account and the two metered OpenAI keys.
var usageOtherRoutes = []int{0, 1, 2}

type usageRoute struct {
	account, label, vendor, route, routeType, binding, credential, credentialSource string
	generation, credentialGeneration                                                int
	window, replyMax                                                                int64
	priceInput, priceOutput                                                         float64
	lane, class, model, source                                                      string
	mode                                                                            seam.ExecutionMode
	destination                                                                     seam.ObservedDestination
	decision                                                                        seam.ContextWindowDecisionSource
	cache, cacheWrite, cacheDurations, reasoning, session                           bool
}

// usageRoutes builds the four routes, each id numbered per kind; the plan
// route names Ollama's direct cloud route, on which every model is priced.
func usageRoutes() []*usageRoute {
	routes := []*usageRoute{
		{label: "Claude Pro", vendor: "anthropic", credentialSource: "subscription-oauth", generation: 3, credentialGeneration: 7, lane: "anthropic-subscription", class: "subscription", model: "claude-sonnet-4-5", source: "anthropic.messages.usage",
			mode: seam.ExecutionModeOrdinary, destination: seam.DestinationRemote, decision: seam.ContextWindowDecisionOperatorConfigured, window: 200000, replyMax: 32000, priceInput: 3, priceOutput: 15, cache: true, cacheWrite: true, cacheDurations: true, reasoning: true},
		{label: "OpenAI API", vendor: "openai", credentialSource: "api-key", generation: 2, credentialGeneration: 4, lane: "openai-api", class: "metered-api", model: "gpt-5.1", source: "openai.responses.usage",
			mode: seam.ExecutionModeOrdinary, destination: seam.DestinationRemote, decision: seam.ContextWindowDecisionTrained, window: 400000, replyMax: 128000, priceInput: 1.25, priceOutput: 10, cache: true, cacheWrite: true, reasoning: true, session: true},
		{label: "OpenAI API mini", vendor: "openai", credentialSource: "api-key", generation: 1, credentialGeneration: 2, lane: "openai-api-mini", class: "metered-api", model: "gpt-5.1-mini", source: "openai.responses.usage",
			mode: seam.ExecutionModeOrdinary, destination: seam.DestinationRemote, decision: seam.ContextWindowDecisionTrained, window: 400000, replyMax: 128000, priceInput: 0.25, priceOutput: 2, cache: true, reasoning: true, session: true},
		{label: "Ollama Cloud", vendor: "ollama", credentialSource: "subscription", generation: 1, credentialGeneration: 1, lane: "ollama-subscription-cloud", class: "subscription", model: "beam:cloud", source: "ollama.chat.usage",
			mode: seam.ExecutionModeOrdinary, destination: seam.DestinationRemote, decision: seam.ContextWindowDecisionOperatorConfigured, window: 262144, replyMax: 16384, routeType: "RT-OLLAMA-SUBSCRIPTION-CLOUD-HTTP"},
	}
	for i, route := range routes {
		route.account, route.route = id(4000000+i+1), id(4000100+i+1)
		if route.routeType == "" {
			route.routeType = id(4000200 + i + 1)
		}
		route.binding, route.credential = id(4000300+i+1), id(4000400+i+1)
	}
	return routes
}

// usageFactNames names each provider's facts in usageCounters order; empty is absent.
var usageFactNames = map[string][]string{
	"anthropic": {"input_tokens", "output_tokens", "cache_read_input_tokens", "cache_creation_input_tokens", "ephemeral_5m_input_tokens", "ephemeral_1h_input_tokens", "thinking_tokens", "total_tokens"},
	"openai":    {"prompt_tokens", "completion_tokens", "cached_tokens", "", "", "", "reasoning_tokens", "total_tokens"},
	"ollama":    {"prompt_eval_count", "eval_count"},
}

type usageSink struct {
	root, path string
	file       *os.File
	enc        *json.Encoder
	months     int
	bytes      int
}

// usageMust fails loudly: a half-written history is useless to the pilot.
func usageMust(err error, what string) {
	if err != nil {
		panic("ramseed: " + what + ": " + err.Error())
	}
}

func (s *usageSink) put(line usagelog.Line) {
	if rel := usagelog.Path(line.At); rel != s.path {
		s.close()
		name := filepath.Join(s.root, filepath.FromSlash(rel))
		usageMust(os.MkdirAll(filepath.Dir(name), 0o700), "usage folder "+rel)
		file, err := os.Create(name)
		usageMust(err, "usage file "+rel)
		s.path, s.file, s.enc = rel, file, json.NewEncoder(file)
	}
	usageMust(s.enc.Encode(line), "usage line "+s.path)
}

func (s *usageSink) close() {
	if s.file == nil {
		return
	}
	usageMust(s.file.Close(), "usage close "+s.path)
	info, err := os.Stat(filepath.Join(s.root, filepath.FromSlash(s.path)))
	usageMust(err, "usage size "+s.path)
	s.months, s.bytes = s.months+1, s.bytes+int(info.Size())
	s.path, s.file, s.enc = "", nil, nil
}

type usageCohort struct{ generation, dispatch int }

type usagePick struct{ route, conversation, agent int }

// seedUsage writes the pilot's history: usageToday requests today, the ten days
// before them on the plan account, older ones on the other accounts, each cohort
// on its own counters, so route and agent do not follow a conversation's place.
func seedUsage(root string, now time.Time) {
	now = now.UTC()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	routes, sink := usageRoutes(), &usageSink{root: root}
	known := make(map[int]usageCohort, usageConversations)
	todayGroups, todayAgents, planGroups, vendors := map[int]bool{}, map[int]bool{}, map[int]bool{}, map[string]bool{}
	seq, planRows, oldRows := 0, 0, 0
	put := func(day, n int, pick func(i int) usagePick) {
		start, limit := dayStart.AddDate(0, 0, -day), dayStart.AddDate(0, 0, 1-day).Add(-time.Second)
		if day == 0 {
			limit = now.Add(-time.Second)
		}
		for i := 0; i < n; i++ {
			p := pick(i)
			state := usageCohort{known[p.conversation].generation + 1, known[p.conversation].dispatch + 1}
			known[p.conversation] = state
			at := start.Add(time.Duration(int64(limit.Sub(start)) / int64(n) * int64(i)))
			line := usageLine(seq, at, limit, routes[p.route], seam.OpaqueID(id(3000000+p.conversation)), p.agent, state.generation, state.dispatch)
			// Admitted at or before the finish it shares with its own time, inside one
			// UTC day and never after the seed's clock.
			if admitted := line.Request.Admitted; admitted.After(line.At) || line.Request.Finished == nil || !line.Request.Finished.Equal(line.At) ||
				line.At.After(now) || admitted.Format("2006-01-02") != line.At.Format("2006-01-02") {
				panic(fmt.Sprintf("ramseed: usage line %d is not admitted and finished inside its UTC day", seq))
			}
			sink.put(line)
			seq++
		}
	}
	planPick := func(int) usagePick {
		pick := usagePick{usagePlanRoute, planRows % usagePlanGroups, planRows / usagePlanGroups % usagePlanAgents}
		planRows++
		planGroups[pick.conversation], vendors[routes[usagePlanRoute].vendor] = true, true
		return pick
	}
	oldDays, older := usagePastDays-(usageRecentDays-1), usageRequests-usageToday-(usageRecentDays-1)*usagePlanDay
	oldPick := func(int) usagePick {
		pick := usagePick{usageOtherRoutes[oldRows%len(usageOtherRoutes)], usageTodayGroups + oldRows%(usageConversations-usageTodayGroups), oldRows / (usageConversations - usageTodayGroups) % len(usageAgents)}
		oldRows++
		return pick
	}
	for d := 0; d < oldDays; d++ {
		n := older / oldDays
		if d < older%oldDays {
			n++
		}
		put(usagePastDays-d, n, oldPick)
	}
	for day := usageRecentDays - 1; day >= 1; day-- {
		put(day, usagePlanDay, planPick)
	}
	put(0, usageToday, func(i int) usagePick {
		planBefore := i * usagePlanToday / usageToday
		if planBefore < (i+1)*usagePlanToday/usageToday {
			return planPick(i)
		}
		others := i - planBefore
		pick := usagePick{usageOtherRoutes[(others+others/usageOtherGroups)%len(usageOtherRoutes)],
			usagePlanGroups + others%usageOtherGroups, others / usageOtherGroups % len(usageAgents)}
		todayGroups[pick.conversation], todayAgents[pick.agent], vendors[routes[pick.route].vendor] = true, true, true
		return pick
	})
	sink.close()
	if seq != usageRequests || planRows != usagePlanToday+(usageRecentDays-1)*usagePlanDay || len(known) != usageConversations ||
		len(todayGroups) != usageOtherGroups || len(todayAgents) != len(usageAgents) || len(planGroups) != usagePlanGroups || len(vendors) != 3 {
		panic(fmt.Sprintf("ramseed: usage requests=%d plan=%d conversations=%d today_groups=%d agents=%d plan_groups=%d vendors=%d",
			seq, planRows, len(known), len(todayGroups), len(todayAgents), len(planGroups), len(vendors)))
	}
	fmt.Printf("ramseed usage requests=%d today=%d plan_requests=%d conversations=%d today_groups=%d plan_groups=%d agents_today=%d plan_agents=%d vendors=%d files=%d bytes=%d avg_line_bytes=%d\n",
		seq, usageToday, planRows, len(known), len(todayGroups), len(planGroups), len(todayAgents), usagePlanAgents, len(vendors), sink.months, sink.bytes, sink.bytes/seq)
}

// usageRand is a deterministic pseudo-random value in [0,mod) for a seed.
func usageRand(seed, mod int) int {
	x := uint64(seed)*6364136223846793005 + 1442695040888963407
	x = (x ^ (x >> 33)) * 0xff51afd7ed558ccd
	x ^= x >> 33
	return int((x >> 12) % uint64(mod))
}

// usageLine is one finished provider request as the usage log stores it.
func usageLine(seq int, at, limit time.Time, route *usageRoute, conv seam.OpaqueID, agent, generation, dispatch int) usagelog.Line {
	counters, input := usageCounters(seq, route)
	dur := max(min(time.Duration(1200+(seq*97)%27000)*time.Millisecond, limit.Sub(at)), time.Millisecond)
	finished := at.Add(dur)
	effect, dispatched := at.Add(dur/6), at.Add(dur/5)
	readAt, window := at.Add(-time.Hour), route.window
	compaction, observationID := seam.DefaultContextCompactionSettings(), seam.OpaqueID(id(5000000+seq))
	stop, sessionID, turnID := seam.StopReasonEndTurn, "", ""
	var session *seam.ProviderSession
	if route.session {
		sessionID, turnID = "sess_"+id(6000000+seq/3), "turn_"+id(6000000+seq)
		session = &seam.ProviderSession{ProviderSessionID: sessionID, ProviderTurnID: turnID}
	}
	switch {
	case seq%53 == 0:
		stop = seam.StopReasonMaxTokens
	case seq%3 == 0:
		stop = seam.StopReasonToolUse
	}
	// The plan account spends nothing of its own: published rates value its lines.
	var cost *usagelog.Cost
	if route.vendor != "ollama" {
		cost = &usagelog.Cost{Amount: fmt.Sprintf("%.6f", (float64(input)*route.priceInput+float64(*counters.OutputTokens)*route.priceOutput)/1e6),
			Currency: "USD", Coverage: "complete"}
	}
	request := &usagelog.Request{
		Attempt: seam.OpaqueID(id(usageIDBase + 4*seq)), Operation: seam.OpaqueID(id(2*usageIDBase + 4*seq)), Conversation: conv,
		Agent: seam.OpaqueID(usageAgents[agent]), Generation: generation, DispatchOrdinal: dispatch,
		Account: seam.OpaqueID(route.account), AccountLabel: route.label, Vendor: route.vendor, Route: seam.OpaqueID(route.route),
		RouteGeneration: route.generation, RouteType: seam.OpaqueID(route.routeType), Binding: seam.OpaqueID(route.binding), Model: route.model, Mode: route.mode,
		RouteModel: &seam.RouteModelIntent{
			AccountID: seam.OpaqueID(route.account), RouteInstanceID: seam.OpaqueID(route.route), RouteTypeID: seam.OpaqueID(route.routeType),
			RouteGeneration: route.generation, CredentialReference: seam.CredentialReferenceID(route.credential), CredentialGeneration: int64(route.credentialGeneration),
			ConfigurationRevision: 1, BillingLaneID: seam.OpaqueID(route.lane), VendorModelID: route.model, ExecutionMode: route.mode, ObservationID: observationID,
		},
		ModelWindow:    &seam.UsageModelWindow{ObservationID: observationID, VendorModelID: route.model, InputTokenLimit: route.window, ObservedAt: &readAt},
		ReplyMaxTokens: route.replyMax, ContextWindowTokens: &window, FullInputWindow: seq%17 == 0, ContextCompaction: &compaction,
		Lane: route.lane, Class: route.class, Outcome: "completed", Coverage: "complete", StopReason: stop, Destination: route.destination,
		Admitted: at, Effect: &effect, Dispatched: &dispatched, Finished: &finished,
		CredentialRef: seam.CredentialReferenceID(route.credential), CredentialGeneration: int64(route.credentialGeneration),
		CredentialSource: route.credentialSource, SessionID: sessionID, TurnID: turnID,
		Cost: cost, Observation: usageObservation(route, counters, input, finished, observationID, session),
	}
	request.UsageCounters = counters
	return usagelog.Line{Kind: usagelog.KindRequest, At: finished, Request: request}
}

// usageCounters is one request's counters in the shape its provider reports.
func usageCounters(seq int, route *usageRoute) (seam.UsageCounters, int64) {
	input, output := int64(1200+usageRand(seq, 46000)), int64(140+usageRand(seq*3+1, 2600))
	read, written := int64(usageRand(seq*5+2, 190000)), int64(usageRand(seq*7+3, 7000))
	thinking, total := output*2/5, input+output
	counters := seam.UsageCounters{InputTokens: &input, OutputTokens: &output}
	switch {
	case route.vendor == "ollama":
		// Published rates price cached input too; no cache read reports zero.
		counters.CacheReadTokens = new(int64)
	case route.cacheDurations:
		five, hour := written*3/5, written-written*3/5
		counters.CacheReadTokens, counters.CacheWriteTokens = &read, &written
		counters.CacheWrite5mTokens, counters.CacheWrite1hTokens = &five, &hour
		counters.ReasoningTokens, total = &thinking, total+read+written
	case route.cacheWrite:
		counters.CacheReadTokens, counters.CacheWriteTokens = &read, &written
		counters.ReasoningTokens, total = &thinking, total+read+written
	case route.cache:
		counters.CacheReadTokens, counters.ReasoningTokens = &read, &thinking
		total += read
	}
	counters.TotalTokens = &total
	return counters, total - output
}

// usageObservation is the provider's retained usage report for one request.
func usageObservation(route *usageRoute, counters seam.UsageCounters, input int64, at time.Time,
	observationID seam.OpaqueID, session *seam.ProviderSession) *seam.UsageObservation {
	names := usageFactNames[route.vendor]
	values := [8]*int64{counters.InputTokens, counters.OutputTokens, counters.CacheReadTokens, counters.CacheWriteTokens, counters.CacheWrite5mTokens, counters.CacheWrite1hTokens, counters.ReasoningTokens, counters.TotalTokens}
	facts := make(map[string]int64, len(names))
	for i, name := range names {
		if name != "" && values[i] != nil {
			facts[name] = *values[i]
		}
	}
	raw, err := json.Marshal(facts)
	usageMust(err, "usage facts")
	last := counters
	return &seam.UsageObservation{Source: route.source, Scope: "request_cumulative",
		Counters: counters, Last: &last, RawFacts: raw,
		ContextWindow:     &seam.ContextWindowEvidence{PlannedTokens: &input, DecisionSource: route.decision},
		ProviderRequestID: "req_" + string(observationID), ProviderSession: session,
		ObservedServiceTier: "standard", ObservedAt: at, EvidenceClass: "vendor_asserted", Complete: true}
}
