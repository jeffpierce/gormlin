// Package documentedlimits holds OpenAI's published maximum input tokens for
// exact API model IDs. OpenAI's GET /v1/models returns only id, created,
// object, owned_by and shutdown_date
// (https://developers.openai.com/api/reference/resources/models/methods/list),
// so the RT-OPENAI-API-HTTP route inventory never carries a limit. This table
// is the vendor-documented tier of the shared context budget resolution.
//
// It also holds the long-context price tier where OpenAI documents one: the
// input size past which the WHOLE request is billed at the long-context rate.
// The project lead's ruling (2026-10-21 14:25) caps the budget window under that tier by
// default, so compaction runs before a conversation becomes premium-priced.
//
// Rules: exact model IDs only (no prefix or family matching); every entry
// cites the OpenAI model page it was read from; a model the docs do not
// describe has no entry; a price tier is recorded only where the model page
// states one. It has no Gormlin imports so the shared budget policy can
// consult it without pulling in the HTTP adapter.
package documentedlimits

import "sync"

// Vendor names the documentation source in operator-facing text.
const Vendor = "OpenAI"

// PricingDocURL is OpenAI's pricing page. It defines the bands as "Short
// context: ≤272K input tokens. Long context: >272K input tokens" and lists a
// separate long-context price for every model tiered below.
const PricingDocURL = "https://developers.openai.com/api/docs/pricing"

// Limit is one documented maximum input. Derived is true when the page
// states only the context window and max output tokens, so InputTokens is
// window minus output rather than a quoted "Maximum input tokens" figure.
//
// PriceTierInputTokens, when positive, is the largest input still billed at
// the standard rate: a request with more input tokens is billed in full at
// the long-context rate. PriceTierDocURL is the pricing page that lists it.
type Limit struct {
	InputTokens          int64
	DocURL               string
	Derived              bool
	PriceTierInputTokens int64
	PriceTierDocURL      string
}

type entry struct {
	inputTokens int64
	docURL      string
	derived     bool
	priceTier   int64
}

const docBase = "https://developers.openai.com/api/docs/models/"

// longContextTier is OpenAI's "272K": the pricing page says "≤272K input
// tokens" is short context, and the 400K-window pages state the same figure
// as "Maximum input tokens: 272,000", so K is 1,000 here.
const longContextTier int64 = 272_000

func stated(tokens int64, page string) entry  { return entry{tokens, docBase + page, false, 0} }
func derived(tokens int64, page string) entry { return entry{tokens, docBase + page, true, 0} }

// tiered marks a model whose page states the long-context price footnote.
func tiered(e entry) entry { e.priceTier = longContextTier; return e }

// Read 2026-10-21; every stated page re-checked the same day. "Stated" entries
// quote the page's "Maximum input tokens". "Derived" entries are pages that
// state only a context window and max output tokens; the input limit is
// window minus output, the relation the stated pages use (1,050,000 - 128,000
// = 922,000; 400,000 - 128,000 = 272,000). Derived reaches the operator.
//
// Tiered entries, read the same day: the GPT-6 pages say "Prompts with more
// than 272K input tokens are priced at 2x input and cache rates and 1.5x
// output for the full request"; the GPT-5.6 pages "Prompts with >272K input
// tokens are priced at 2x input and 1.5x output for the full request"; the
// gpt-5.5 and gpt-5.4 pages "prompts with >272K input tokens are priced at 2x
// input and 1.5x output for the full session for standard, batch, and flex".
// The 400K-window models stop at 272,000 input tokens and have no tier.
var limits = map[string]entry{
	// Stated: "1,050,000 context window", "Maximum input tokens: 922,000".
	"gpt-6-astra": tiered(stated(922_000, "gpt-6-astra")),
	"gpt-6.1-sol": tiered(stated(922_000, "gpt-6.1-sol")),
	"gpt-6-luna":  tiered(stated(922_000, "gpt-6-luna")),
	"gpt-6-sol":   tiered(stated(922_000, "gpt-6-sol")),
	// Stated; the gpt-5.6-sol page says the gpt-5.6 alias routes to it.
	"gpt-5.6-sol":   tiered(stated(922_000, "gpt-5.6-sol")),
	"gpt-5.6":       tiered(stated(922_000, "gpt-5.6-sol")),
	"gpt-5.6-terra": tiered(stated(922_000, "gpt-5.6-terra")),
	"gpt-5.6-luna":  tiered(stated(922_000, "gpt-5.6-luna")),
	// Derived: "1,050,000 context window", "128,000 max output tokens".
	"gpt-5.5":            tiered(derived(922_000, "gpt-5.5")),
	"gpt-5.5-2026-04-23": tiered(derived(922_000, "gpt-5.5")),
	"gpt-5.4":            tiered(derived(922_000, "gpt-5.4")),
	"gpt-5.4-2026-03-05": tiered(derived(922_000, "gpt-5.4")),
	// Stated: "400,000 context window", "Maximum input tokens: 272,000".
	"gpt-5.4-mini":            stated(272_000, "gpt-5.4-mini"),
	"gpt-5.4-mini-2026-03-17": stated(272_000, "gpt-5.4-mini"),
	"gpt-5":                   stated(272_000, "gpt-5"),
	"gpt-5-2025-08-07":        stated(272_000, "gpt-5"),
	"gpt-5-mini":              stated(272_000, "gpt-5-mini"),
	"gpt-5-mini-2025-08-07":   stated(272_000, "gpt-5-mini"),
	"gpt-5-nano":              stated(272_000, "gpt-5-nano"),
	"gpt-5-nano-2025-08-07":   stated(272_000, "gpt-5-nano"),
	// Derived: "400,000 context window", "128,000 max output tokens".
	"gpt-5.2":            derived(272_000, "gpt-5.2"),
	"gpt-5.2-2025-12-11": derived(272_000, "gpt-5.2"),

	// Read 2026-11-10 (the project lead: gpt-6.1-terra ran at the 200,000 default): every
	// model of the project lead's API inventory whose page states a window, all derived.
	// A dated ID uses its alias's page, as above. gpt-live-1,
	// gpt-5-search-api and chat-latest state no window and have no entry.
	// "1,050,000 context window", "128,000 max output tokens"; the
	// gpt-6.1-terra and gpt-5.4-pro pages state the 272K price footnote, the
	// gpt-5.5-pro page does not.
	"gpt-6.1-terra":          tiered(derived(922_000, "gpt-6.1-terra")),
	"gpt-5.4-pro":            tiered(derived(922_000, "gpt-5.4-pro")),
	"gpt-5.4-pro-2026-03-05": tiered(derived(922_000, "gpt-5.4-pro")),
	"gpt-5.5-pro":            derived(922_000, "gpt-5.5-pro"),
	"gpt-5.5-pro-2026-04-23": derived(922_000, "gpt-5.5-pro"),
	// "400,000 context window", "128,000 max output tokens".
	"gpt-5.4-nano":            derived(272_000, "gpt-5.4-nano"),
	"gpt-5.4-nano-2026-03-17": derived(272_000, "gpt-5.4-nano"),
	"gpt-5.3-codex":           derived(272_000, "gpt-5.3-codex"),
	"gpt-5.2-pro":             derived(272_000, "gpt-5.2-pro"),
	"gpt-5.2-pro-2025-12-11":  derived(272_000, "gpt-5.2-pro"),
	"gpt-5.1":                 derived(272_000, "gpt-5.1"),
	"gpt-5.1-2025-11-13":      derived(272_000, "gpt-5.1"),
	// "400,000 context window", "272,000 max output tokens".
	"gpt-5-pro":            derived(128_000, "gpt-5-pro"),
	"gpt-5-pro-2025-10-06": derived(128_000, "gpt-5-pro"),
	// "1,047,576 context window", "32,768 max output tokens".
	"gpt-4.1":                 derived(1_014_808, "gpt-4.1"),
	"gpt-4.1-2025-04-14":      derived(1_014_808, "gpt-4.1"),
	"gpt-4.1-mini":            derived(1_014_808, "gpt-4.1-mini"),
	"gpt-4.1-mini-2025-04-14": derived(1_014_808, "gpt-4.1-mini"),
	// "128,000 context window", "16,384 max output tokens".
	"gpt-4o":                 derived(111_616, "gpt-4o"),
	"gpt-4o-2024-08-06":      derived(111_616, "gpt-4o"),
	"gpt-4o-2024-11-20":      derived(111_616, "gpt-4o"),
	"gpt-4o-mini":            derived(111_616, "gpt-4o-mini"),
	"gpt-4o-mini-2024-07-18": derived(111_616, "gpt-4o-mini"),
	// "200,000 context window", "100,000 max output tokens".
	"o3":                derived(100_000, "o3"),
	"o3-2025-04-16":     derived(100_000, "o3"),
	"o3-pro":            derived(100_000, "o3-pro"),
	"o3-pro-2025-06-10": derived(100_000, "o3-pro"),
}

// observed holds what each model's own page stated when model discovery last
// read it in this run (Observe). It is consulted before the table above, so
// the vendor's page is the source and the table covers only a model whose
// page has not been read since Gormlin started.
var observed = struct {
	sync.RWMutex
	byModel map[string]entry
}{byModel: map[string]entry{}}

// Observe records the input limit a model's page states: the tokens, the page
// address, whether the limit was derived from the window and maximum output,
// and the long-context price tier when the page states one (else zero).
func Observe(modelID, pageURL string, inputTokens int64, derived bool, priceTier int64) {
	if modelID == "" || inputTokens <= 0 {
		return
	}
	observed.Lock()
	observed.byModel[modelID] = entry{inputTokens, pageURL, derived, priceTier}
	observed.Unlock()
}

// InputTokenLimit returns OpenAI's documented maximum input tokens for the
// exact model ID, the page that documents it, whether it was derived, and the
// long-context price tier when the model has one. What the model's page stated
// in this run comes first; the table answers until the page has been read.
func InputTokenLimit(modelID string) (Limit, bool) {
	observed.RLock()
	e, ok := observed.byModel[modelID]
	observed.RUnlock()
	if !ok {
		e, ok = limits[modelID]
	}
	if !ok || e.inputTokens <= 0 {
		return Limit{}, false
	}
	out := Limit{InputTokens: e.inputTokens, DocURL: e.docURL, Derived: e.derived}
	if e.priceTier > 0 {
		out.PriceTierInputTokens, out.PriceTierDocURL = e.priceTier, PricingDocURL
	}
	return out, true
}
