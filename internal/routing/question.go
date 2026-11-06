package routing

import "time"

// The decision model and the one question it answers. This block is the only
// definition: the Ollama client sends it, receipts carry QuestionVersion, and
// README.md describes it. Change QuestionVersion whenever any text here
// changes, so receipts from different wordings are never compared as equal.
const (
	// DeciderName is the decider in routing.choice receipts.
	DeciderName = "ollama-systemone"
	// DecisionModel is the Ollama tag Gormlin asks, DecisionModelDigest the
	// manifest digest that tag must have (Ollama /api/tags), and
	// DecisionModelBytes its download size, shown on the Download action.
	// Ollama cannot pull or run a model by digest, so the pin is checked: a
	// tag with any other digest is "not the pinned model" and is never asked.
	DecisionModel       = "tev1:0.8b"
	DecisionModelDigest = "sha256:abc31fdb0bf52506cc47091145ac19c4cfb509b73a6841789324f9e32200c099"
	DecisionModelBytes  = 833606657
	// DecisionModelURL is the model's library page.
	DecisionModelURL = "https://ollama.com/library/tev1"
	// MinOllamaVersion is the version tev1:0.8b declares it requires
	// (Ollama /api/show "requires").
	MinOllamaVersion = "0.40.4"

	// QuestionVersion names this exact question and criteria text, sent with
	// the efficient option first (option order changes the answer). v1 sent
	// capable first (0.9.928 and 0.9.929 only).
	QuestionVersion      = "route-role.v2"
	QuestionID           = "role"
	QuestionInstructions = "Which model should answer this request?"
	CriterionEfficient   = "A fast low-cost model fully handles it: greetings, short factual answers, simple rewording, routine lookups, small mechanical edits."
	CriterionCapable     = "Needs the strongest model: multi-step reasoning, hard debugging, system design, subtle or long code changes, careful analysis or synthesis."

	// CapableThreshold: the capable role answers when p(capable) >= 0.5.
	// Fixed; there is no setting.
	CapableThreshold = 0.5

	// StateLimitBytes bounds the state sent to the decision model. Measured
	// 2026-11-05 on Jeff's machine with tev1:0.8b on a CPU-only Ollama 0.40.4
	// (20 unique states per size): 1 KB p95 714 ms, 2 KB 1328 ms, 4 KB
	// 1850 ms, 8 KB 3591 ms. 1 KB is the largest measured bound whose CPU p95
	// stays at or under 1 s.
	StateLimitBytes = 1024
)

const (
	// DecisionTimeout bounds one decision when the model is already loaded:
	// about 4x the measured CPU-only p95 at StateLimitBytes (714 ms).
	DecisionTimeout = 3 * time.Second
	// DecisionLoadAllowance is added when Ollama does not list the model as
	// loaded (/api/ps): measured cold loads were 1.3 s (CPU) and 4.2 s (GPU,
	// first load from disk).
	DecisionLoadAllowance = 10 * time.Second
)
