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

	// QuestionVersion names this exact question and legend. It is one
	// "score" question over Levels ordered levels, lowest first; the decided
	// level is the argmax of the returned level probabilities (no threshold).
	// Measured 2026-11-05 on tev1:0.8b over 16 synthetic prompts (4 per
	// level): 12/16 exact, 16/16 within one level (level 3 was 1/4 exact).
	QuestionVersion      = "route-level.v1"
	QuestionID           = "tier"
	QuestionInstructions = "How capable a model does this request need?"

	// StateLimitBytes bounds the state sent to the decision model. Measured
	// 2026-11-05 on Jeff's machine with tev1:0.8b on a CPU-only Ollama 0.40.4,
	// unique states, this score question: 768 B p95 725 ms, 1 KB 912 ms (40
	// runs; one busier 20-run sample read 1096 ms), 1.5 KB 1111 ms, 2 KB
	// 1366 ms, 4 KB 2042 ms, 8 KB 4384 ms. 1 KB is the largest measured bound
	// whose CPU p95 stays at or under 1 s.
	StateLimitBytes = 1024
)

// LevelLegend is the score question's criteria, level 0 first. The array
// order is the level order Tev1 scores against.
var LevelLegend = [Levels]string{
	"trivial: greetings, acknowledgements, short facts, simple rewording",
	"routine: ordinary questions, summaries, small or mechanical code edits",
	"hard: multi-step reasoning, debugging, design, careful analysis",
	"frontier: the hardest problems — novel proofs, deep research synthesis, large subtle changes",
}

const (
	// DecisionTimeout bounds one decision when the model is already loaded:
	// about 3x the measured CPU-only p95 at StateLimitBytes (912 ms).
	DecisionTimeout = 3 * time.Second
	// DecisionLoadAllowance is added when Ollama does not list the model as
	// loaded (/api/ps): measured cold loads were 1.3 s (CPU) and 4.2 s (GPU,
	// first load from disk).
	DecisionLoadAllowance = 10 * time.Second
)
