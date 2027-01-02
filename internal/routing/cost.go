package routing

import (
	"math/big"
	"sort"
	"strconv"
	"strings"
)

// How Auto picked its member among those at or above the decided level
// (Decision.ChosenBy).
const (
	// ChosenByCacheCost: the candidate with the lowest expected cost for this
	// request, cache state included.
	ChosenByCacheCost = "cache_cost"
	// ChosenByLevelMember: no candidate could be priced (CostReport.Why), so
	// the decided level's own member, as a pool without costs picks it.
	ChosenByLevelMember = "level_member"
	// ChosenByCacheWarm: no candidate could be priced, but one is warm, so Auto
	// takes the lowest-level warm candidate rather than a cold level member
	// (CostReport.Why is WhyCacheWarmUnpriced). Cache state needs no price.
	ChosenByCacheWarm = "cache_warm"
)

// WhyCacheWarmUnpriced is CostReport.Why when nothing was priced and the
// choice went to a warm candidate instead of the level's cold member.
const WhyCacheWarmUnpriced = "cache_warm_unpriced"

// CandidateCost is one candidate's expected cost for this request.
type CandidateCost struct {
	Member int
	Model  string
	Level  int
	// Warm is true when this model served this conversation within the cache
	// lifetime it last wrote with (TTL: "5m" or "1h" from the split counts,
	// "30m" on an OpenAI route, whose requests never ask for another). TTL is
	// "" when neither tells the lifetime.
	Warm bool
	TTL  string
	// LastServedSeconds is how long ago this model last served this
	// conversation; -1 when it never has.
	LastServedSeconds int64
	// CachedTokens is, for a warm candidate, the prefix as of this model's
	// own last request here: the part its cache holds (the rest is written).
	CachedTokens int64
	// CostUSD is the exact decimal expected cost; "" when unpriced, and then
	// Unpriced is the typed cause (a missing rate is never guessed).
	CostUSD  string
	Unpriced string
	// The window this candidate has for this conversation (cost_window.go):
	// WindowChecked says a window check ran; WindowTokens is 0 and WindowUnknown
	// names why when it could not be resolved. Dropped is why the candidate left
	// the price comparison ("" when it is still in it).
	WindowChecked               bool
	WindowTokens, UsableTokens  int64
	GuideAdjustTokens           int64 // window check only, never part of CostUSD
	WindowSource, WindowUnknown string
	Dropped                     string
}

// CostInputs are the facts every candidate's cost is computed from, each
// from one authority (internal/routecost).
type CostInputs struct {
	// The conversation request behind PrefixTokens. Used only for projecting
	// the guide at a candidate's window, never to change the quoted input.
	PrefixRequest *PrefixRequest `json:"-"`
	// PrefixTokens is the conversation's last request's whole input (cache
	// reads and writes included); NewInputTokens what joins it uncached (that
	// request's reply); ExpectedOutput the output expected for this request.
	PrefixTokens, NewInputTokens, ExpectedOutput int64
	// PendingTokens is the estimated size of the message being sent now, which
	// joins the request as uncached input; PendingSource says how it was
	// estimated (PendingInput.Source). The request's size is SizeTokens.
	PendingTokens int64
	PendingSource string
	// PrefixSource, ExpectedOutputSource and WriteTTL say where each came
	// from (WriteTTL is the lifetime a cold candidate's cache write is priced
	// at: the conversation's last observed split, "" when none).
	PrefixSource, ExpectedOutputSource, WriteTTL string
}

// SizeTokens is the whole input every candidate is quoted at: the prefix, the
// reply that joins it and the message being sent. Pricing charges a higher
// rate past a provider's size boundary, so this is what decides which rate.
func (in CostInputs) SizeTokens() int64 {
	return in.PrefixTokens + in.NewInputTokens + in.PendingTokens
}

// PendingInput is the estimated size of the message being priced, from the
// caller that holds it (a chat send, or a task's prompt). Source says whose
// estimate it is and what was counted.
type PendingInput struct {
	Tokens int64
	Source string
}

// CostReport is what the cost choice compared. Why is set when no candidate
// could be priced or there was none.
type CostReport struct {
	Inputs     CostInputs
	Candidates []CandidateCost
	Why        string
}

// CostCandidates are the members a cost choice may pick for minLevel: those
// at that level or above, image-capable ones only when the message has
// images and some are (Pick's preference), in pool order.
func CostCandidates(pool Pool, minLevel, images int, noImage func(i int) bool) []int {
	var at, capable []int
	for i, m := range pool.Members {
		if m.LevelOf() < minLevel {
			continue
		}
		at = append(at, i)
		if images > 0 && noImage != nil && !noImage(i) {
			capable = append(capable, i)
		}
	}
	if images > 0 && noImage != nil && len(capable) > 0 {
		return capable
	}
	return at
}

// ChooseByCost replaces level's member with the cheapest priced candidate:
// the lowest CostUSD, then the lower member level, then pool order. With no
// priced candidate the level's own decision stands and ChosenBy says so, except
// that a warm candidate (never one dropped for the window) beats a cold level
// member when the only cause is that nothing could be priced. The
// judged effort applies to whichever model runs (the request's need, not the model's).
func ChooseByCost(pool Pool, level Decision, report CostReport) Decision {
	out := level
	out.Cost = &report
	out.ChosenBy = ChosenByLevelMember
	priced := make([]CandidateCost, 0, len(report.Candidates))
	for _, c := range report.Candidates {
		if c.Dropped == "" && c.CostUSD != "" {
			if _, ok := new(big.Rat).SetString(c.CostUSD); ok {
				priced = append(priced, c)
			}
		}
	}
	if len(priced) == 0 {
		if out.Cost.Why == "" {
			switch dropped := report.Dropped(); {
			case dropped > 0 && dropped == len(report.Candidates):
				out.Cost.Why = WhyAllWouldForceCompaction
			case dropped > 0 && anyPriced(report):
				out.Cost.Why = WhyAllPricedWouldForceCompaction
			default:
				out.Cost.Why = "no_candidate_priced"
				if warm, ok := warmUnpriced(report, level.Chosen); ok && warm != level.Chosen {
					out.Cost.Why = WhyCacheWarmUnpriced
					out.Chosen, out.ChosenBy, out.Selection = warm, ChosenByCacheWarm, ChosenByCacheWarm
					out.Order = orderFirst(pool, warm)
					out.Effort, out.EffortSource = EffortFor(pool.Members[warm], level.JudgedEffort)
				}
			}
		}
		return out
	}
	sort.SliceStable(priced, func(i, j int) bool {
		a, _ := new(big.Rat).SetString(priced[i].CostUSD)
		b, _ := new(big.Rat).SetString(priced[j].CostUSD)
		if c := a.Cmp(b); c != 0 {
			return c < 0
		}
		if priced[i].Level != priced[j].Level {
			return priced[i].Level < priced[j].Level
		}
		return priced[i].Member < priced[j].Member
	})
	chosen := priced[0].Member
	out.Chosen, out.ChosenBy, out.Selection = chosen, ChosenByCacheCost, SelectCacheCost
	out.Order = orderFirst(pool, chosen)
	out.Effort, out.EffortSource = EffortFor(pool.Members[chosen], level.JudgedEffort)
	return out
}

// warmUnpriced is the warm candidate that is still in the comparison (not
// dropped for its window): the lowest level, the level's own member first
// among equals, then pool order.
func warmUnpriced(report CostReport, levelMember int) (int, bool) {
	best, found := CandidateCost{}, false
	for _, c := range report.Candidates {
		if !c.Warm || c.Dropped != "" {
			continue
		}
		if !found || c.Level < best.Level || (c.Level == best.Level && c.Member == levelMember) {
			best, found = c, true
		}
	}
	return best.Member, found
}

// orderFirst is the fallback sequence: chosen, then the rest in pool order.
func orderFirst(pool Pool, chosen int) []int {
	order := []int{chosen}
	for i := range pool.Members {
		if i != chosen {
			order = append(order, i)
		}
	}
	return order
}

// CandidatesText is the receipt form: model:level:warm|cold:cost_usd, with
// "unpriced" in place of a cost that could not be computed.
func (r CostReport) CandidatesText() string {
	parts := make([]string, 0, len(r.Candidates))
	for _, c := range r.Candidates {
		state, cost := "cold", c.CostUSD
		if c.Warm {
			state = "warm"
		}
		if cost == "" {
			cost = "unpriced"
		}
		parts = append(parts, c.Model+":"+strconv.Itoa(c.Level)+":"+state+":"+cost+c.windowText())
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// anyPriced reports whether some candidate has a computable cost, dropped or not.
func anyPriced(report CostReport) bool {
	for _, c := range report.Candidates {
		if _, ok := new(big.Rat).SetString(c.CostUSD); ok && c.CostUSD != "" {
			return true
		}
	}
	return false
}
