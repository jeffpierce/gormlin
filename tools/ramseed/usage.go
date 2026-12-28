// Usage history for the hosted RAM pilot: usage/<YYYY-MM>.jsonl, invented lines
// shaped like a real host's, replayed at boot by internal/usage/store.go.

package main

import (
	"bufio"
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
)

// usageAgents are the standing agents the seeded requests belong to.
var usageAgents = []string{"agent:prime:main", "agent:gormwright:main", "agent:luna:main", "agent:gormlin:assistant"}

// usageRoute is one of the pilot's four routes: four accounts, routes, lanes and
// models, each with its provider's counter, cache and price shape.
type usageRoute struct {
	account, label, vendor, route, routeType, binding, credential, credentialSource string
	generation, credentialGeneration                                                int
	window, replyMax                                                                int64
	priceInput, priceOutput                                                         float64
	lane, class, model, source, serviceTier                                         string
	mode                                                                            seam.ExecutionMode
	destination                                                                     seam.ObservedDestination
	decision                                                                        seam.ContextWindowDecisionSource
	observation                                                                     seam.ContextWindowObservationSource
	cache, cacheWrite, cacheDurations, reasoning, session                           bool
}

// usageRoutes builds the four routes; each id is numbered per kind.
func usageRoutes() []*usageRoute {
	routes := []*usageRoute{
		{label: "Claude Pro", vendor: "anthropic", credentialSource: "subscription-oauth", generation: 3, credentialGeneration: 7,
			lane: "anthropic-subscription", class: "subscription", model: "claude-sonnet-4-5", source: "anthropic.messages.usage", serviceTier: "standard",
			mode: seam.ExecutionModeOrdinary, destination: seam.DestinationRemote, decision: seam.ContextWindowDecisionOperatorConfigured, window: 200000, replyMax: 32000,
			priceInput: 3, priceOutput: 15, cache: true, cacheWrite: true, cacheDurations: true, reasoning: true},
		{label: "OpenAI API", vendor: "openai", credentialSource: "api-key", generation: 2, credentialGeneration: 4,
			lane: "openai-api", class: "metered-api", model: "gpt-5.1", source: "openai.responses.usage", serviceTier: "standard",
			mode: seam.ExecutionModeOrdinary, decision: seam.ContextWindowDecisionTrained, window: 400000, replyMax: 128000,
			priceInput: 1.25, priceOutput: 10, cache: true, cacheWrite: true, reasoning: true, session: true},
		{label: "Google AI", vendor: "google", credentialSource: "api-key", generation: 1, credentialGeneration: 1,
			lane: "google-api", class: "metered-api", model: "gemini-2.5-pro", source: "gemini.generateContent.usage", serviceTier: "standard",
			mode: seam.ExecutionModeOrdinary, decision: seam.ContextWindowDecisionTrained, window: 1048576, replyMax: 65536,
			priceInput: 1.25, priceOutput: 10, cache: true, reasoning: true},
		{label: "This machine", vendor: "ollama", credentialSource: "local", generation: 1, credentialGeneration: 1,
			lane: "local-ollama", class: "local", model: "qwen3-coder:30b", source: "ollama.chat.usage",
			mode: seam.ExecutionModeOrdinary, destination: seam.DestinationLocal, decision: seam.ContextWindowDecisionOllamaDefault,
			observation: seam.ContextWindowObservationOllamaRunner, window: 262144, replyMax: 16384},
	}
	for i, route := range routes {
		route.account, route.route = id(4000000+i+1), id(4000100+i+1)
		route.routeType, route.binding = id(4000200+i+1), id(4000300+i+1)
		route.credential = id(4000400 + i + 1)
	}
	return routes
}

// usageFactNames names each provider's numeric facts in usageCounters order; an
// empty name is a counter that provider does not report.
var usageFactNames = map[string][]string{
	"anthropic": {"input_tokens", "output_tokens", "cache_read_input_tokens", "cache_creation_input_tokens", "ephemeral_5m_input_tokens", "ephemeral_1h_input_tokens", "thinking_tokens", "total_tokens"},
	"openai":    {"prompt_tokens", "completion_tokens", "cached_tokens", "", "", "", "reasoning_tokens", "total_tokens"},
	"google":    {"prompt_token_count", "candidates_token_count", "cached_content_token_count", "", "", "", "thoughts_token_count", "total_token_count"},
	"ollama":    {"prompt_eval_count", "eval_count"},
}

// usageSink appends lines to the month file of their time, a month at a time.
type usageSink struct {
	root, path string
	file       *os.File
	buf        *bufio.Writer
	enc        *json.Encoder
	lines      int
	months     int
	allLines   int
	allBytes   int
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
		s.path, s.file, s.lines = rel, file, 0
		buf := bufio.NewWriterSize(file, 1<<20)
		s.buf, s.enc = buf, json.NewEncoder(buf)
	}
	usageMust(s.enc.Encode(line), "usage line "+s.path)
	s.lines++
}

func (s *usageSink) close() {
	if s.file == nil {
		return
	}
	usageMust(s.buf.Flush(), "usage flush "+s.path)
	usageMust(s.file.Close(), "usage close "+s.path)
	info, err := os.Stat(filepath.Join(s.root, filepath.FromSlash(s.path)))
	usageMust(err, "usage size "+s.path)
	s.months, s.allLines, s.allBytes = s.months+1, s.allLines+s.lines, s.allBytes+int(info.Size())
	s.path, s.file, s.buf, s.enc, s.lines = "", nil, nil, nil, 0
}

// seedUsage writes the pilot's history: usageToday requests admitted and finished
// today, the rest over the previous usagePastDays, on the four routes.
func seedUsage(root string, now time.Time) {
	now = now.UTC()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	routes, base, extra := usageRoutes(), (usageRequests-usageToday)/usagePastDays, (usageRequests-usageToday)%usagePastDays
	type conversation struct{ generation, dispatch int }
	known, sink := make(map[int]conversation, usageConversations), &usageSink{root: root}
	seq, today := 0, 0
	for offset := usagePastDays; offset >= 0; offset-- {
		n := base
		if offset > usagePastDays-extra {
			n++
		} else if offset == 0 {
			n = usageToday
		}
		start := dayStart.AddDate(0, 0, -offset)
		// Nothing is stamped in the future or across its day, so "today" is whole.
		limit := start.AddDate(0, 0, 1).Add(-time.Second)
		if cutoff := now.Add(-time.Second); cutoff.Before(limit) {
			limit = cutoff
		}
		if limit.Before(start) {
			limit = start
		}
		weights, total := make([]int64, n), int64(0)
		for i := range weights {
			weights[i] = 550 + int64(usageRand(seq+i, 1001))
			total += weights[i]
		}
		prefix := int64(0)
		for _, weight := range weights {
			prefix += weight
			at := start.Add(time.Duration(float64(limit.Sub(start)) * float64(prefix-weight/2) / float64(total)))
			index := (seq * 37) % usageConversations
			state, seen := known[index]
			if seen {
				state = conversation{state.generation + 1, state.dispatch + 1}
			} else {
				state = conversation{1, 1}
			}
			known[index] = state
			line := usageLine(seq, at, limit, routes[seq%len(routes)],
				seam.OpaqueID(id(3000000+index)), state.generation, state.dispatch)
			sink.put(line)
			if offset == 0 {
				today++
				if day := now.Format("2006-01-02"); line.At.After(now) || line.Request.Admitted.After(now) ||
					line.At.Format("2006-01-02") != day || line.Request.Admitted.Format("2006-01-02") != day {
					panic("ramseed: today's usage line is not admitted and finished today")
				}
			}
			seq++
		}
	}
	sink.close()
	lines, bytes := sink.allLines, sink.allBytes
	if lines != usageRequests || today != usageToday || len(known) != usageConversations {
		panic(fmt.Sprintf("ramseed: usage lines=%d today=%d conversations=%d", lines, today, len(known)))
	}
	fmt.Printf("ramseed usage requests=%d today=%d conversations=%d files=%d bytes=%d avg_line_bytes=%d\n",
		lines, today, len(known), sink.months, bytes, bytes/lines)
}

// usageRand is a deterministic pseudo-random value in [0,mod) for a seed.
func usageRand(seed, mod int) int {
	x := int64(seed+1)*6364136223846793005 + 1442695040888963407
	x = (x ^ (x >> 33)) * 0xff51afd7ed558ccd
	x ^= x >> 33
	return int((uint64(x) >> 12) % uint64(mod))
}

// usageLine is one finished provider request as the usage log stores it.
func usageLine(seq int, at, limit time.Time, route *usageRoute, conv seam.OpaqueID, generation, dispatch int) usagelog.Line {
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
	purpose, requestedBy := "", ""
	if seq%211 == 0 {
		purpose, requestedBy = "mcp_sampling", "palace"
	} else if seq%97 == 0 {
		purpose = "context_summary"
	}
	cost := fmt.Sprintf("%.6f", (float64(input)*route.priceInput+float64(*counters.OutputTokens)*route.priceOutput)/1e6)
	request := &usagelog.Request{
		Attempt: seam.OpaqueID(id(usageIDBase + 4*seq)), Operation: seam.OpaqueID(id(2*usageIDBase + 4*seq)),
		Conversation: conv, Agent: seam.OpaqueID(usageAgents[seq%len(usageAgents)]),
		Purpose: purpose, RequestedBy: requestedBy, Generation: generation, DispatchOrdinal: dispatch,
		Account: seam.OpaqueID(route.account), AccountLabel: route.label, Vendor: route.vendor,
		Route: seam.OpaqueID(route.route), RouteGeneration: route.generation, RouteType: seam.OpaqueID(route.routeType),
		Binding: seam.OpaqueID(route.binding), Model: route.model, Mode: route.mode,
		RouteModel: &seam.RouteModelIntent{
			AccountID: seam.OpaqueID(route.account), RouteInstanceID: seam.OpaqueID(route.route),
			RouteTypeID: seam.OpaqueID(route.routeType), RouteGeneration: route.generation,
			CredentialReference: seam.CredentialReferenceID(route.credential), CredentialGeneration: int64(route.credentialGeneration),
			ConfigurationRevision: 1, BillingLaneID: seam.OpaqueID(route.lane), VendorModelID: route.model,
			ExecutionMode: route.mode, ObservationID: observationID,
		},
		ModelWindow:    &seam.UsageModelWindow{ObservationID: observationID, VendorModelID: route.model, InputTokenLimit: route.window, ObservedAt: &readAt},
		ReplyMaxTokens: route.replyMax, ContextWindowTokens: &window, FullInputWindow: seq%17 == 0, ContextCompaction: &compaction,
		Lane: route.lane, Class: route.class, Outcome: "completed", Coverage: "complete",
		StopReason: stop, Destination: route.destination,
		Admitted: at, Effect: &effect, Dispatched: &dispatched, Finished: &finished,
		CredentialRef: seam.CredentialReferenceID(route.credential), CredentialGeneration: int64(route.credentialGeneration),
		CredentialSource: route.credentialSource, SessionID: sessionID, TurnID: turnID,
		Cost: &usagelog.Cost{Amount: cost, Currency: "USD", Coverage: "complete"}, Observation: usageObservation(route, counters, input, finished, observationID, session),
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
	evidence := &seam.ContextWindowEvidence{PlannedTokens: &input, DecisionSource: route.decision}
	observedAt := at
	if observed := route.window; route.observation != seam.ContextWindowObservationNone {
		evidence.ObservedTokens, evidence.ObservationSource, evidence.ObservedAt = &observed, route.observation, &observedAt
	}
	return &seam.UsageObservation{Source: route.source, Scope: "request_cumulative",
		Counters: counters, Last: &last, RawFacts: raw, ContextWindow: evidence,
		ProviderRequestID: "req_" + string(observationID), ProviderSession: session,
		ObservedServiceTier: route.serviceTier, ObservedAt: at, EvidenceClass: "vendor_asserted", Complete: true}
}
