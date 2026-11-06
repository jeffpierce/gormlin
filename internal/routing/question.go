package routing

import "time"

// The decision model and the two questions it answers. This block is the only
// definition: the Ollama client sends it, receipts carry QuestionVersion, and
// README.md describes it. Change QuestionVersion whenever any text here
// changes, so receipts from different wordings are never compared as equal.
const (
	// DeciderName is the decider in routing.choice receipts.
	DeciderName = "ollama-systemone"
	// DecisionModel is the Ollama tag Gormlin asks (the explicit -q8_0 tag: the bare
	// tev1:0.8b resolves to a different platform variant on Apple Silicon, so only the
	// explicit tag names the same GGUF blob everywhere), DecisionModelDigest the
	// manifest digest that tag must have (Ollama /api/tags), and
	// DecisionModelBytes its download size, shown on the Download action.
	// Ollama cannot pull or run a model by digest, so the pin is checked: a
	// tag with any other digest is "not the pinned model" and is never asked.
	DecisionModel       = "tev1:0.8b-q8_0"
	DecisionModelDigest = "sha256:abc31fdb0bf52506cc47091145ac19c4cfb509b73a6841789324f9e32200c099"
	DecisionModelBytes  = 833606657
	// DecisionModelURL is the model's library page.
	DecisionModelURL = "https://ollama.com/library/tev1"
	// MinOllamaVersion is the version tev1:0.8b-q8_0 declares it requires
	// (Ollama /api/show "requires").
	MinOllamaVersion = "0.40.4"

	// QuestionVersion names these exact questions, the legend and the rule
	// (LevelFor). Two questions on the same state, each in its own request,
	// sent in parallel: asked together in one request, Tev1's score answers
	// shift. A "noul" work gate: below WorkGate the level is 0; otherwise one
	// "score" question over Levels ordered levels, lowest first, decides by
	// its argmax. The legend names the four roles of Jeff's swarm tiers
	// (implement, reconcile, join, plan). Measured 2026-11-05 on tev1:0.8b (the same Q8_0 blob)
	// (GPU) over 16 synthetic prompts labelled by role and 8 remarks: 12/16
	// exact, 16/16 within one level, 8/8 remarks at level 0; the earlier
	// capability legend (trivial, routine, hard, frontier) with the same gate
	// read 11/16, 15/16, 8/8 on those labels. Pasted content raises the work
	// probability (a pasted config before "thanks, that's the one" read up to
	// 0.63), yet 36 of 36 padded low-work states (128-1000 B) stayed level 0.
	QuestionVersion = "route-level.v2"

	WorkQuestionID           = "work"
	WorkQuestionInstructions = "Does this message ask the assistant to do some work, such as answer a question, write, explain, analyze or fix something? Greetings, remarks, reactions and small talk do not."
	// WorkGate is the fixed gate: a work probability below it is level 0.
	// There is no setting.
	WorkGate = 0.5

	TierQuestionID           = "tier"
	TierQuestionInstructions = "How capable a model does this request need?"

	// StateLimitBytes bounds the state sent to the decision model (longer
	// text keeps its start and its end, state.go). Measured
	// 2026-11-05 on Jeff's machine with tev1:0.8b on a CPU-only Ollama 0.40.4,
	// unique states, the score question alone: 768 B p95 725 ms, 1 KB 912 ms
	// (40 runs; one busier 20-run sample read 1096 ms), 1.5 KB 1111 ms, 2 KB
	// 1366 ms, 4 KB 2042 ms, 8 KB 4384 ms. 1 KB is the largest measured bound
	// whose CPU p95 stays at or under 1 s.
	StateLimitBytes = 1024
)

// LevelLegend is the score question's criteria, level 0 first: the roles of
// Jeff's swarm tiers (Haiku/Luna implement, Sonnet/Terra reconcile, Opus/Sol
// join, Fable/Astra plan or orchestrate deep research). The array order is
// the level order Tev1 scores against.
var LevelLegend = [Levels]string{
	"implement: greetings and remarks, short facts, rewording, and focused tasks with a clear spec (write, edit or fix code, answer a question)",
	"reconcile: review or combine finished work, compare options, ordinary analysis and summaries",
	"join: integrate several parts into one working whole, hard debugging across components, system design",
	"plan: plan a large piece of work, or orchestrate deep research across many sources",
}

const (
	// DecisionTimeout bounds one decision (both requests) when the model is
	// already loaded. Measured 2026-11-05 on CPU-only Ollama 0.40.4 (default
	// OLLAMA_NUM_PARALLEL=1, which runs the two requests one after the other):
	// the pair at StateLimitBytes p95 1527 ms, max 1697 ms (40 unique 1 KB
	// states; one after the other read 1479 ms); short messages p95 750 ms.
	// About 2x that p95 (the score question alone was 912 ms when this was set).
	DecisionTimeout = 3 * time.Second
	// DecisionLoadAllowance is added when Ollama does not list the model as
	// loaded (/api/ps): measured cold loads were 1.3 s (CPU) and 4.2 s (GPU,
	// first load from disk).
	DecisionLoadAllowance = 10 * time.Second
)
