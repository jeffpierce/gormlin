package routing

import "time"

// The decision model and the three questions it answers. This block is the only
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
	DecisionModel       = "tev1:4b-q4_K_M"
	DecisionModelDigest = "sha256:608e3a13eec386ad34b657b1dcefe89e98c489f0cd6a3287ac2bb613db2f93da"
	DecisionModelBytes  = 2783461248
	// DecisionModelURL is the model's library page.
	DecisionModelURL = "https://ollama.com/library/tev1"
	// MinOllamaVersion is the version tev1:4b-q4_K_M declares it requires
	// (Ollama /api/show "requires").
	MinOllamaVersion = "0.40.4"

	// QuestionVersion names these exact questions, the legends and the rules
	// (LevelFor, EffortOf). Three questions on the same state, each in its
	// own request, sent in parallel: asked together in one request, Tev1's
	// score answers shift. The effort question is judged independently of the
	// level and the model (Jeff 2026-11-05 22:08). A "noul" work gate: below
	// WorkGate the level is 0; otherwise one
	// "score" question over Levels ordered levels, lowest first, decides by
	// its argmax. The legend names the four roles of Jeff's swarm tiers
	// (implement, reconcile, join, plan). Measured 2026-11-05 on tev1:0.8b (the same Q8_0 blob)
	// (GPU) over 16 synthetic prompts labelled by role and 8 remarks: 12/16
	// exact, 16/16 within one level, 8/8 remarks at level 0; the earlier
	// capability legend (trivial, routine, hard, frontier) with the same gate
	// read 11/16, 15/16, 8/8 on those labels. Pasted content raises the work
	// probability (a pasted config before "thanks, that's the one" read up to
	// 0.63), yet 36 of 36 padded low-work states (128-1000 B) stayed level 0.
	QuestionVersion = "route-level.v3"

	WorkQuestionID           = "work"
	WorkQuestionInstructions = "Does this message ask the assistant to do some work, such as answer a question, write, explain, analyze or fix something? Greetings, remarks, reactions and small talk do not."
	// WorkGate is the fixed gate: a work probability below it is level 0.
	// There is no setting.
	WorkGate = 0.5

	TierQuestionID           = "tier"
	TierQuestionInstructions = "How capable a model does this request need?"

	// The effort question: a "score" over EffortLegend; the judged effort is
	// its argmax (EffortOf), and admission clamps it to the chosen model's
	// advertised levels. Measured 2026-11-05 on tev1:0.8b (GPU) over 34
	// synthetic messages labelled by Jeff's effort rule (coding with minor
	// judgment calls is high even on a cheap model): 18-19/34 exact and
	// 30-31/34 within one step over two runs, against 17/34 and 24/34 for the
	// fixed level table it replaces (low, low, medium, high).
	EffortQuestionID           = "effort"
	EffortQuestionInstructions = "How much care does this request need?"
	// EffortRule names EffortOf plus the admission clamp in receipts.
	EffortRule = "tev1_argmax_clamped"

	// StateLimitBytes bounds the state sent to the decision model (longer
	// text keeps its start and its end, state.go). Measured
	// 2026-11-05 on Jeff's machine with tev1:0.8b on a CPU-only Ollama 0.40.4,
	// unique states, the score question alone: 768 B p95 725 ms, 1 KB 912 ms
	// (40 runs; one busier 20-run sample read 1096 ms), 1.5 KB 1111 ms, 2 KB
	// 1366 ms, 4 KB 2042 ms, 8 KB 4384 ms. 1 KB is the largest measured bound
	// whose CPU p95 stays at or under 1 s.
	StateLimitBytes = 1024
)

// EffortLevels are the efforts the effort question scores, lowest first;
// EffortLegend is its criteria in that order (the order Tev1 scores against).
var (
	EffortLevels = [4]string{"low", "medium", "high", "xhigh"}
	EffortLegend = [4]string{
		"low: answer directly: greetings, facts, rewording, nothing to work out",
		"medium: some care: a routine change or explanation with a few steps to get right",
		"high: careful thought: code or analysis where details and edge cases matter",
		"xhigh: maximum care: subtle correctness, many interacting parts, mistakes are costly",
	}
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
	// DecisionTimeout bounds one decision (all its requests) when the model is
	// already loaded. Measured 2026-11-06 on tev1:4b-q4_K_M, Ollama 0.40.4
	// (OLLAMA_NUM_PARALLEL=1: the three requests run one after another),
	// 120 mixed messages plus 60 states at the 1 KB bound, total decision time:
	// GPU (RTX 5070 Ti) p50 140 ms, p95 339 ms, p99 401 ms, max 413 ms;
	// CPU-only (Ryzen 7 9800X3D, 8 threads; CUDA and Vulkan hidden) mixed
	// p50 2.9 s, p95 5.0 s, p99 6.9 s, 1 KB states p50 7.8 s, p95 12.1 s,
	// p99 12.7 s, max 12.7 s. 15 s is the CPU p99 plus about 18%: a CPU-only
	// machine can run Auto but every message waits seconds for the decision
	// (a message near the 1 KB bound about 8 s); a GPU machine decides in
	// well under a second. The earlier 3 s fitted the 0.8b and is not enough
	// for the 4B on a CPU.
	DecisionTimeout = 15 * time.Second
	// DecisionLoadAllowance is added when Ollama does not list the model as
	// loaded (/api/ps): measured cold decisions (unload, then one decision,
	// disk cache warm) were 3.9 and 4.1 s on the GPU and 5.3 s on the CPU,
	// load included; 10 s is about twice the larger.
	DecisionLoadAllowance = 10 * time.Second
	// DecisionKeepAlive is the keep_alive sent on every decision request:
	// -1 keeps the model loaded in Ollama until Ollama quits or the operator
	// unloads it, so Auto never pays the cold start after the first decision
	// (Ollama 0.40.4 honors it on /v1/systemone: /api/ps expires_at moved to
	// the year 2319; "30m" and 5 min default were honored too).
	DecisionKeepAlive = -1
)
