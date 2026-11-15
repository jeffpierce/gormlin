# routing: route pools, Auto and the decision model

A pool is a named, ordered list of exact members. Each member is one account,
route and model (the same fields a model chip choice carries), an effort, and a
**level** the operator sets explicitly: 0 implement, 1 reconcile, 2 join, 3 plan
(the roles of the project lead's swarm tiers: Haiku/Luna implement, Sonnet/Terra reconcile,
Opus/Sol join, Fable/Astra plan or orchestrate deep research).
A pool is a choice value: it can be selected anywhere a model is selected (composer
model chip, a standing agent's `model: pool:<name>`, the global default). The
precedence of those places is unchanged.

Pools live in the `route_pools` section of `settings.json` and are edited in
Admin (Route pools). Saving checks the pool and refuses it with the exact cause.
A pool saved before levels has a `tier` per member: quick, standard (or
untagged) and deep read as levels 0, 1 and 2, with one INFO receipt per pool
(`routing: pool tiers read as levels`); the next save writes the levels.

## The decision model

For each accepted message on a pool or on Auto, Gormlin asks a local decision
model which of four ordered levels it needs. It calls **only the operator's
local Ollama**: Gormlin's one Ollama URL setting, `MemoryEmbeddingOllamaURL`
(Admin > General > Memory palace > "Embedding ollama URL"; default
`http://localhost:11434`), read at each call so an edit applies to the next
decision. A URL that is not localhost or a loopback address is refused
(`decider_ollama_not_local`); nothing is embedded in Gormlin and nothing leaves
the machine for this decision.

- **API:** Ollama's decision-model endpoint, `POST /v1/systemone`
  (https://ollama.com/blog/ollama-now-supports-jev-style-decision-models,
  2026-09-29; checked against Ollama 0.40.4 on
  2026-11-05). Three questions on the same state, sent exactly as declared in
  `question.go` (`QuestionVersion` `route-level.v3`), each in its own request,
  in parallel (asked together in one request, Tev1's score answers shift):
  - `work` (`noul`): "Does this message ask the assistant to do some work, such
    as answer a question, write, explain, analyze or fix something? Greetings,
    remarks, reactions and small talk do not." Ollama returns p(yes).
  - `tier` (`score`): "How capable a model does this request need?", with the
    four-role legend as an ordered array, level 0 first: "implement: greetings
    and remarks, short facts, rewording, and focused tasks with a clear spec
    (write, edit or fix code, answer a question)", "reconcile: review or combine
    finished work, compare options, ordinary analysis and summaries", "join:
    integrate several parts into one working whole, hard debugging across
    components, system design", "plan: plan a large piece of work, or
    orchestrate deep research across many sources". Ollama returns a
    probability per level (`"0"`..`"3"`), a weighted score and a confidence.
  - `effort` (`score`): "How much care does this request need?" over four
    efforts, low first (see Effort below). It sets the effort, never the level.
    Option order changes Tev1's answers, so it is fixed (a capable-first
    two-option build misrouted a one-line rename).
- **Model:** Tev1 (https://ollama.com/library/tev1) fine-tuned for these three
  questions, two pinned builds (Apache-2.0, requires Ollama 0.40.4), both
  checked by manifest digest (`decision_model.go`): `jeffrpierce/gormlin-router:4b-q4_k_m`
  (2.8 GB, `sha256:4d344df00d1d…`) where Ollama runs it on a GPU or Metal, and
  `jeffrpierce/gormlin-router:0.8b-q8_0` (834 MB, `sha256:00324534504c…`) where Ollama runs
  on the CPU only. Published 2026-11-10 at
  https://ollama.com/jeffrpierce/gormlin-router; each pinned digest is the
  sha256 of the manifest the registry serves (what a pulled copy reports), not
  of a locally built copy. Fine-tune
  result, measured 2026-11-08 (level exact on
  the project lead's traffic 88.8% and 88.9%, against 64.6% and 63.1% for stock
  `tev1:4b-q4_K_M` and `tev1:0.8b`). Which one is
  active comes from what Ollama itself declares: once a decision model is loaded,
  `/api/ps` gives its `size` and `size_vram`; fully in GPU memory is the 4B,
  anything less is the CPU and the 0.8B (the 4B is then unloaded). Before a
  decision model has loaded, any other model resident in the same Ollama is the
  evidence (the embedding model normally is; it is the one Ollama URL setting):
  one with size_vram > 0 means a GPU, so the 4B is offered and used; models
  resident with size_vram 0 mean CPU only, so the 0.8B is offered and the 4B is
  never downloaded. Only when nothing at all is resident does the first decision
  run the 4B (probe bound 15 s) and read the evidence after it. Gormlin does no
  hardware detection of its own. The Auto row and `routing.choice`
  (`decision_processor`, `decision_model_why`) say which model is active and
  why; a `routing: decision model selected` receipt names the evidence. Ollama
  cannot pull or run a model by digest, so Gormlin checks `/api/tags` before each
  decision: a tag with another digest is reported and never asked. The bounds per
  build, with their measurements, are in `decision_model.go`.
- **Rule:** work below 0.5 is level 0; otherwise the decided level is the
  argmax of the four probabilities (an exact tie goes to the lower level). The
  0.5 gate is fixed; there is no setting. Either request failing refuses the
  send; there is no one-question fallback.
- **Measured** 2026-11-05 on tev1:0.8b (GPU) over 16 synthetic prompts labelled
  by role and 8 remarks (greetings, reactions, small talk): 12/16 exact, 16/16
  within one level, 8/8 remarks at level 0. The earlier capability legend
  (trivial, routine, hard, frontier) with the same gate read 11/16, 15/16, 8/8
  on those labels; without the gate, 1 of 8 remarks reached level 0: the project lead's
  remark "This will either blow up spectacularly, or be AMAZING." scored level
  2 (p2 0.644) and went to Opus; its work probability is 0.15.
- **Length:** pasted content raises the work probability (a pasted config before
  "thanks, that's the one" read 0.38-0.63 against 0.02 alone) and nudges the
  score up a level, but 36 of 36 padded low-work states (128-1000 B of log,
  config or prose) stayed at level 0, as did 3 of 4 long low-work messages up
  to 1.8 KB (a 990 B "fix the typo" request over a paragraph read level 1,
  p0 0.46 / p1 0.49). There is no length rule.
- **State:** the message's text (host notes left out), then one line naming
  attachments by kind, count and file name (`[Attached: 1 image (shot.png)]`);
  attachment content is never sent. The state is at most 1024 bytes. Longer
  text is its start and its end: the first half and the last half of the room
  left after the attachment line, joined by a line holding "…", each cut on a
  UTF-8 boundary (`state_cut=head_tail` in receipts; `whole` otherwise), so a
  request written after a long paste reaches the decision model. Measured
  2026-11-05 (GPU, 18 messages over 1 KB, 10 of them with the request at the
  end): head and tail 15-16/18 exact, 17-18/18 within one, against 10-15/18 and
  16/18 for the first 1024 bytes alone, over two runs. The 1 KB cap is a fixed bound; the per-build latencies measured at
  it (4B and 0.8B, GPU and CPU-only) are in `decision_model.go`.
- **Latency of the three requests:** a CPU-only Ollama at its default
  `OLLAMA_NUM_PARALLEL=1` runs them one after another. The measurements for each
  build (4B on GPU and on CPU, 0.8B on CPU, mixed messages and 1 KB states, cold
  loads) are in `decision_model.go`, the one place they are kept.
- **Timeout:** per build, for all requests together when Ollama lists the model
  as loaded (`/api/ps`): 3 s for the 4B on a GPU, 7 s for the 0.8B on the CPU,
  15 s for the first decision while the processor is still unknown; plus 10 s
  when the model is not loaded. The values are `DecisionGPU`, `DecisionCPU` and
  `DecisionProbeTimeout` in `decision_model.go`.
- **Host-driven turns** (child results, job results, wakes) are decided the
  same way, on their own text. **DAG tasks** naming a pool are decided on the
  task prompt.
- Choosing a specific model never touches the decision model.

**No fallback, no rules.** If Ollama is not reachable, is older than 0.40.4
(`/api/version`), or lacks the pinned model, the Chat menu's Auto row is shown
disabled with that exact reason, and a send on Auto or a named pool is refused
with the cause (`decider_ollama_not_local`, `decider_unreachable`, `decider_ollama_too_old`,
`decider_model_absent`, `decider_digest_mismatch`). A decision that fails
(`decider_timeout`, `decider_http_status`, `decider_bad_reply`,
`decider_request_failed`) refuses the send the same way.

**Getting the model.** When the model is absent or not the pinned digest, the
disabled Auto row offers one action, "Download <active decision model> (size)". It pulls the
tag through Ollama's `/api/pull`, shows Ollama's progress on the row, then
checks the pulled tag has the pinned digest (if the library tag has moved on,
the pulled model is refused and the reason says so). Gormlin never pulls on its
own. `--test-decision-model-digest=sha256:<hex>` replaces the pin for tests and
witnesses only.

## Auto (no pool needed)

The Chat model menu always offers **Auto**: a pool of up to four members the
host builds per message from the project lead's declared tiers, fed to the same decision,
admission and receipts.

- **Per account.** The project lead, 2026-11-05: with one configured provider account,
  Auto uses it; with more than one, the menu offers one Auto row per account
  route ("Claude subscription · Auto", "Codex · Auto") and the operator picks
  the vendor and payer. The choice is `pool_id: "auto"` plus that account,
  route, route type, credential reference, payer and mode. Every member copies
  that route and sets only the model, so Auto never switches account, payer or
  mode, and never mixes accounts. An account route whose model list is not read
  yet shows its Auto row disabled with the reason.
- **The tier map.** `contracts/catalog/model-tiers.v2.json` is the project lead's spec
  (19:27-19:39): level 0 flash (Haiku, Luna, third-party flash models), 1
  Sonnet/Terra, 2 Opus/Sol and open-weight models of that class, 3
  Fable/Astra; the researched rows (2026-11-05) keep each
  vendor's claimed tier (the project lead: believe the vendor's claim), and a flash-named
  model is level 0 unless its vendor claims big-class parity. A model is read
  to its canonical name: host prefix or suffix stripped (OpenRouter
  `vendor/`, kept as the maker; Fireworks `accounts/<x>/models/`; an Ollama
  or OpenRouter `:tag`; a trailing snapshot date such as `-20251001` or
  `-0731`), lowercased, dash-joined versions written with dots
  (`claude-opus-5-5` is `claude-opus-5.5`). A row matches the whole name or
  the name up to a `-` or `.` that continues it (`gemma-4` matches
  `gemma-4-31b-it`); `*` matches anything; a row with a vendor matches only
  that host prefix, or a direct route. The most specific row wins: for a
  flash-named model a flash row first, then the longest family. A model no row
  matches is left out of Auto, never guessed: one INFO receipt per model and
  route, and it is listed in the Auto reply's `excluded` (`not_in_tier_map`).
- **Current models only** (project lead, 18:03). A family is the name with its
  versions replaced by `*` (`claude-opus`, `gpt-*-sol`, `deepseek-v*-flash`,
  `kimi-k*`); within a family on a route only the newest version is a
  candidate (`claude-opus-5-5` over `claude-opus-5` over `claude-opus-4-8`;
  `gpt-6-luna` over `gpt-5.6-luna`; `deepseek-v4.1-flash` over
  `deepseek-v4-flash`), and the row for that version gives the level
  (`glm-5.3` is 2 although `glm-5.2` is 1). Each older model is receipted with
  the model that replaced it (`superseded_by`); an equal version keeps the
  plain ID over a host variant (`:batch`), else the first listed
  (`same_version_as`). An older generation whose ID has another shape (a size
  or `-vl` suffix) is a different family and stays a candidate.
- **Vendor preference.** When one route lists current models of several
  families at one level (an aggregator offering Haiku, Luna and a Gemini Flash
  at level 0), the vendor listed first in the operator's vendor preference
  answers; of two of one vendor, the one the tier map names exactly beats one
  it places by prefix or pattern (`gpt-6-luna` over `gpt-6-luna-pro`), then the
  listing order. The others are receipted
  (`vendor_preference`), and the pick is receipted once (`routing: auto level
  pick`). The preference is one setting, `vendor_order` in the `route_pools`
  section, edited in Admin > Route pools > Vendor preference. With nothing
  saved the default is the vendors of the configured direct accounts in the
  order they were added (Anthropic, OpenAI, Google accounts), then every other
  vendor the tier map names, alphabetically.
- **A missing level** is answered by the nearest level's member, the lower one
  on a tie (`AutoLevel.answered_by` in the reply).
- **Also left out:** a model marked unavailable on the route or reported
  without tool calling. Effort is `auto`.
- **Cannot route.** The route disabled or changed, its model list not read
  yet, no current model of a mapped family (`auto_no_tiered_models`), or the
  decision model not ready: the menu row is shown disabled with the exact
  reason, and a send is refused with the same cause.
- **The cheapest model at or above the level** (project lead, 2026-11-05 21:19). For
  Auto the decided level is the minimum: the candidates are Auto's members at
  that level or above (one per level, vendor preference already applied; the
  image-capable ones when the message has images), and the one with the lowest
  expected cost for this request runs (`selection=cache_cost`; a tie goes to
  the lower level). The decided level still sets the effort. Each cost is
  prefix tokens at the model's cache-read rate when warm or its cache-write
  rate when cold, plus new input at its input rate, plus the expected output
  at its output rate (`internal/routecost`), each input from one authority:
  - **Prefix:** the conversation's last completed request's input count, cache
    reads and writes included, from the usage log. New input is that
    request's reply, which joins the prompt uncached. The pending message is
    also included as estimated uncached input, with its estimate source recorded
    in `PendingInput.Source`. Every candidate's input size includes the prefix,
    the prior reply, and this pending estimate (`CostInputs.SizeTokens`).
  - **Warm:** that model served this conversation within the lifetime it last
    wrote with (5m or 1h, from the usage log's `cache_write_5m` /
    `cache_write_1h` counts), measured from when the provider took that
    request. On an OpenAI route (API or Codex) usage counts writes without a
    lifetime; Gormlin's requests never ask for one, and neither does the Codex
    app-server, so every write is OpenAI's default 30-minute kind (GPT-5.6 and
    later) and the window is 30m (`internal/routecost/candidate.go`
    `requestedTTL` cites the request builders). A warm model's cache holds the
    prefix only as far as its own last request in this conversation: that much
    is priced at its cache-read rate, and what other models' turns added since
    at its cache-write rate (the request writes it; `warm_cached` in the
    receipt is `model:cached/prefix`). A cold candidate's whole prefix is
    written at the conversation's last observed lifetime, or 30m on an OpenAI
    route.
  - **Rates:** the pricing catalog, through the same request rules and
    arithmetic as usage valuation (`pricing.Store.Quote` keeps nothing).
  - **Expected output:** the conversation's last reply; for a first message
    the median output of the account's last 20 requests
    (`account_median_of_<n>`), or 0 with none.
  A candidate that cannot be priced is receipted (`routing: candidate
  unpriced`, with the cause) and left out. With none priced, the level's own
  member runs (`chosen_by=level_member`, `cost_why`). Prices are never guessed.
  Named pools pick by level as before.
- **Persistence.** Auto is saved like any model chip choice and survives
  restart. A DAG task cannot name Auto (`task_pool_auto_chat_only`).
- The menu reads Auto with the `auto` query of `gormlin.routing.pools.v1`; the
  reply's `auto` carries the members, the per-level picks (`levels`: model,
  vendor, competing candidates, or the nearest level that answers), the vendor
  order used, what was left out and why, and the decider's status (`decider`,
  with the latest download). The Download action is the `pull_decision_model`
  command; the vendor preference is read with `list` and saved with
  `save_vendor_order`.

## When the decision runs

Once per accepted message, in `internal/message`, just before the route is
qualified. The chosen member then goes through the normal admission, so payer,
credential and route exactness are unchanged. The member is frozen for the
whole turn, including tool-loop redispatch; a pool never switches models
mid-turn.

Member selection for the decided level: the first member in pool order at
that level. With none, the member at the nearest level, the lower one on a tie
(`+nearest_level`); for Auto that is a route lacking a level. If the
message has images, members whose route is observed not to accept images are
skipped first (`+image_filter`); if every member reports no image input the
order stands (`+no_image_member`). A saved pool member whose level is missing
or out of range after the legacy read is refused at send
(`route_pool_member_level_missing`).

## Effort

A member's effort is empty (the usual sources: chat, agent, Admin), a fixed
level, or `auto`. Fixed levels use source `pool`. `auto` is the effort the
decision model judged for the message with source `auto` (project lead, 2026-11-05
22:08): a third question on the same state, `effort` (score), "How much care
does this request need?", over low ("answer directly: greetings, facts,
rewording, nothing to work out"), medium ("some care: a routine change or
explanation with a few steps to get right"), high ("careful thought: code or
analysis where details and edge cases matter") and xhigh ("maximum care:
subtle correctness, many interacting parts, mistakes are costly"); the effort
is the argmax, judged apart from the level and the model, so a cheap model
can run a coding task at high. Either effort sits below an explicit chat
effort and above the agent and Admin efforts, and is clamped to the levels the
chosen model advertises (`ResolveConcreteEffort`; receipts
`effort_rule=tev1_argmax_clamped`). Measured 2026-11-05 (GPU, 34 messages
labelled by the project lead's rule that coding with minor judgment calls is high even on
a cheap model): 18-19/34 exact and 30-31/34 within one step, against 17/34
and 24/34 for the fixed table it replaced (levels 0-1 low, 2 medium, 3 high).

**Chat floor** (project lead, 2026-11-09 20:23): a chat message decided at level 0
never runs below medium (`ChatEffort`, rule `chat_level0_min_medium`): Haiku
at low never used the persona, and at medium or higher it did. A judged low
becomes medium, with a `routing: chat effort floor applied` receipt beside
`routing.choice` (which then shows `effort=medium effort_judged=low`). DAG
tasks keep the judged effort.

## When the chosen member cannot run

Default: the turn fails right there with a typed error naming the pool, the
member (position, model, account) and the reason: an admission failure
(signed out, credential or route unavailable) or an unexpired rate-limit
cooldown on that exact route. Nothing else runs.

Per-pool opt-in `on failure, try the next member`: the next members are tried in
the order chosen-first, then pool order. Each activation writes a WARN receipt
(`routing: fallback activated`) and a transcript notice on that turn
(`route_pool_fallback`). If no member can run the turn fails naming the last.

Failures that happen after the provider has accepted the request (a rate limit
or refusal in the response) are the normal turn outcome; the pool does not
re-send a request whose effect may have happened.

## Observability

- `routing.choice` INFO receipt: `decision_point` (`route_choice` or
  `dag_task`), pool, `decider=ollama-systemone`, `decision_model`,
  `model_digest`, `question_version`, `level`, `p0`..`p3` (the four level
  probabilities, numbers only), `work_p` (the work probability), `gate`
  (`work_below_half` or `score`), `score`, `confidence`,
  `rule=work_gate_then_argmax`, `effort_judged`, `effort_p` (the four effort
  probabilities), `effort_rule`, `state_bytes`, `state_capped`, `state_cut`,
  `decision_latency_ms` (all requests) with `work_latency_ms`,
  `tier_latency_ms` and `effort_latency_ms` (each request), `timeout_ms`,
  `model_loaded`, `member` (model), `selection`, `level_source` (`pool` or
  `auto:catalog:model-tiers.v2`), `member_levels`, effort and source, and attachment
  counts. An Auto choice by cost adds `min_level`, `member_level`,
  `chosen_by` (`cache_cost` or `level_member`), `candidates`
  (`[model:level:warm|cold:cost_usd,...]`, `unpriced` for a cost that could
  not be computed), `prefix_tokens` and `prefix_source`, `new_input_tokens`,
  `expected_output` and `expected_output_source`, `ttl` and, when nothing was
  priced, `cost_why`. Message text is never logged.
- `routing: candidate unpriced` INFO receipt per candidate left out, with its
  cause (`pricing_rate_missing:<categories>`, a valuation rule's refusal).
- `--debug=routing` adds the unrounded probabilities, each decision request and
  reply (sizes, timeout, latency), each Auto build (members, levels,
  vendor order, excluded count), member modality reads, download progress and
  each cost candidate (`routing: cost candidate`: warm, `cache_ttl`,
  `last_served_s`, `cost_usd`).
- `routing: decision model status` INFO receipt once per change of the
  decider's status (ready, or the cause).
- `routing: decision failed` WARN receipt, once per refused send, with the cause.
- `routing: decision model download started` / `finished` receipts, and
  `routing: decision model download failed` WARN with the cause.
- `routing: member cannot run` and `routing: fallback activated` WARN receipts.
- `routing: route label` receipt, also shown as the turn's transcript line:
  `pool name -> model, effort` (`Auto -> model, effort` for Auto).
- `routing: pool unusable` receipt when a send is refused before any member is
  tried (pool missing, Auto with no member), with the cause.

## DAG tasks

A DAG task may name a pool as its route model. The member is picked each time
the task is admitted (so a retry picks again): the decision model reads the
task's own prompt, bounded the same way. A decision failure holds the task with
the decider's cause. The chosen member's concrete account, route and model go
to child admission, and its effort is used when the task sets none.

A member "cannot run" for a task when it is no longer valid against the saved
provider configuration (route removed or disabled, account or payer changed).
Default: the task is held with a typed `task_pool_member_unavailable` cause
naming the member. With the pool's opt-in, the next member is tried; each use is
a WARN receipt (`routing: fallback activated`, `decision_point=dag_task`) and a
`pool_fallback` line in the run log.
