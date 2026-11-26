# Auto routing

Auto is a choice in the chat model menu. Instead of you picking a model for each message, Gormlin asks a small model that runs on your own computer how demanding the message is, then runs the cheapest suitable model on the account you chose. Greetings and quick questions go to a small, cheap model. Hard debugging and big plans go to a larger one.

The small model is called Tev1. It runs in Ollama on this machine. Nothing about the decision leaves your computer, and Gormlin never reads attachment contents to make it.

Auto has no rules to write and no fallback. If Tev1 cannot decide, the message is not sent and the chat tells you why. Choosing a specific model never involves Tev1.

## What you need

- **Ollama 0.40.4 or newer**, running on this machine. Gormlin only talks to the Ollama address set in Admin > General > Memory palace > "Embedding ollama URL" (default `http://localhost:11434`). An address that is not this machine is refused.
- **The decision model** (Tev1, fine-tuned for Gormlin's routing), in one of two builds: `jeffrpierce/gormlin-router:4b-q4_k_m` (2.8 GB download), used when your Ollama runs it on a GPU, and `jeffrpierce/gormlin-router:0.8b-q8_0` (834 MB), used when your Ollama runs on the CPU only. You do not choose; see [GPU or CPU](#the-decision-model-gpu-or-cpu). Gormlin checks that your copy is exactly the build it expects (a pinned digest). A copy of the same tag with a different digest is not used.
- **At least one provider account** in Admin > Providers, with its model list read.

Memory: Tev1 asks Ollama to keep it loaded, so it holds its memory (more than its download size) for as long as Ollama runs. The first Auto message after a fresh start is slower while it loads.

## Choosing Auto

Open the model menu in the chat composer. An Auto row is always the first row.

- With one provider account, you see one **Auto** row.
- With several accounts, you see one Auto row per account route (for example "Claude subscription" and "Codex"). The row you pick fixes the account, payer and mode. Auto never switches account or mixes accounts. Every model it picks comes from that account's own model list.

Your choice is saved like any model choice and is still there after a restart. When Auto is selected, each reply's transcript line reads `Auto -> <model>, <effort>`, so you can see what ran.

### When Auto cannot run

An Auto row is listed for each account route where Auto has a model to choose from. If the chat's saved choice is Auto and Auto can no longer run there, the row stays, greyed: it says "Can't run right now", its tooltip gives the reason, and a send on it is refused with the same reason. When the account route is fine and only the decision model is not ready, the row is still listed and the menu's footer offers **Set up Auto**, which opens Admin > Route pools > Auto.

| What it says (in short) | What it means | What to do |
| --- | --- | --- |
| "No models yet." | No provider account has a model to pick from. | Add one in Admin > Providers. |
| "This account's model list has not been read yet. Refresh it in the model picker." | The account's models have not loaded. | Wait a moment and reopen the menu; the row rereads when the account's models arrive. |
| "...could not be reached... Start Ollama to use Auto." | Ollama is not running at the configured address. | Start Ollama. |
| "This machine runs Ollama X; jeffrpierce/gormlin-router:4b-q4_k_m needs Ollama 0.40.4 or newer. Update Ollama to use Auto." | Ollama is too old. | Update Ollama. |
| "The decision model jeffrpierce/gormlin-router:4b-q4_k_m is not in this machine's Ollama. Download it (2.8 GB) to use Auto." | Model missing. | Use Download in Admin > Route pools > Auto (below). |
| "Ollama's jeffrpierce/gormlin-router:4b-q4_k_m is <digest>, not the pinned <digest>..." | You have the tag, but not the expected build. | Use Download to fetch the pinned one. |
| "Auto stays on one account..." / "The route this conversation uses was removed from <account> in Admin > Providers..." | The account route was removed, disabled or changed. | Choose Auto again on an available account. |
| "...lists no chat models..." or a message about no current model of a mapped family | The account has no model Auto can place on a level. | Pick a model yourself, or add a different account. |
| "Auto asks only this machine's Ollama; the configured Ollama URL ... is not this machine." | The URL points off-machine. | Point it at localhost. |
| "Ollama's model list could not be read (...)" | Ollama answered the version check but not the model list. | Check Ollama, then reopen the menu. |

The model tags in these messages name the build Auto is using at that moment, the 4B or the 0.8B.

Nothing polls on a timer. Opening the menu reads each Auto row, and the host answers from the decision model status it holds, asking Ollama again in the background when that status is not ready or is more than 15 seconds old. A changed status is pushed to the open menu and to Admin's Auto section, so starting Ollama or finishing a download turns the row on without you doing anything; the memory figure the row reports comes from that same status.

## Downloading the decision model

Admin > Route pools > Auto is where Auto's setup lives: a status line, a **Download (<size>)** button when the model is missing or is the wrong build (for example **Download (2.8 GB)**), and **Check again** while it is not ready. The status line's tooltip carries the host's full sentence, and names the build Auto would use now.

1. Click Download. The line reads `Downloading… <percent>%` and updates a few times a second; the tooltip gives Ollama's latest status and the model tag.
2. When Ollama finishes, Gormlin checks that the pulled model has the expected digest. If it does, the line reads **Ready.** and Auto can decide.
3. If the tag in Ollama's library has moved on and the pulled model is not the expected build, Gormlin refuses it and says why (`pulled_digest_mismatch`).

If a download fails, the line reads "Download failed." and the tooltip "The last download failed: <cause>.", and Download is offered again. A download that makes no progress for 2 minutes is stopped (`no_progress_for_120s`). Only one download runs at a time.

Gormlin never downloads the model by itself. Only this button does.

## The four levels

For each message, Tev1 picks one of four levels. The levels are roles, from lightest to heaviest.

| Level | Role | What Tev1 is told this means |
| --- | --- | --- |
| 0 | Implement | Greetings and remarks, short facts, rewording, and focused tasks with a clear spec (write, edit or fix code, answer a question). |
| 1 | Reconcile | Review or combine finished work, compare options, ordinary analysis and summaries. |
| 2 | Join | Integrate several parts into one working whole, hard debugging across components, system design. |
| 3 | Plan | Plan a large piece of work, or orchestrate deep research across many sources. |

How the level is decided:

1. Tev1 is first asked whether the message asks for work at all (a question, writing, analysis, a fix). Greetings, reactions and small talk do not. If the answer is below 0.5, the message is level 0. This 0.5 gate is fixed; there is no setting.
2. Otherwise Tev1 scores all four levels and the most likely one wins (a tie goes to the lower level).

What Tev1 reads: the message text, plus one line naming attachments by kind, count and file name (for example `[Attached: 1 image (shot.png)]`). Attachment contents are never sent. The whole thing is capped at 1 KB. A longer message is sent as its start and its end, so a request written after a long paste still gets through.

### Which model runs

Gormlin builds Auto's members from the account's own model list, using the built-in tier map (level 0 is the flash and small models such as Haiku and Luna, level 1 Sonnet and Terra class, level 2 Opus and Sol class, level 3 Fable and Astra class).

- Only the newest version of each model family on that account is considered. Models the tier map does not know are left out rather than guessed.
- When several vendors offer a model at one level (an aggregator, for instance), the vendor you ranked highest wins. Set the order in Admin > Route pools > Vendor preference. With nothing saved, it follows the direct accounts in the order you added them.
- A level with no model borrows the nearest level's model (the lower one on a tie).
- The decided level is a minimum. Gormlin prices the models at that level and above, counting what the conversation already has cached with each model, and runs the cheapest. A tie goes to the lower level. If no candidate can be priced, the model for the decided level itself runs; the one exception is a candidate already warm for this conversation, which runs instead because its cache needs no price.
- Auto does not pick a model that would force the conversation to be compacted. Before comparing prices, Gormlin checks each candidate's window for this conversation (the same window the conversation would use when sent there, including your choice of the full window past a model's price line) against the size being priced. A model whose window cannot hold the conversation without compacting it is left out, even if it is cheaper; it still appears in the log with the reason. Models that stay in are priced at the true size. If every candidate would force compaction, the model for the decided level itself runs.
- If the message has images, models that do not accept images are skipped first.

The chosen model then goes through normal admission, so your account, payer and credentials are exactly what you selected. The model is fixed for the whole turn, including tool calls.

## Effort

Tev1 also judges how much care a message needs, separately from the level, by asking a third question over four efforts: low, medium, high, xhigh. The most likely one is used. This is independent of the model, so a cheap model can run a coding task at high effort.

- Your own explicit effort choice in the chat is stronger than the judged effort.
- The judged effort is stronger than an agent's or Admin's default effort.
- It is then clamped to what the chosen model offers: an effort the model does not offer is replaced by the model's own default, else medium, else its lowest level.

A chat message decided at level 0 never runs below medium, so a judged low runs as medium. DAG tasks keep the judged effort.

The effort actually used appears in the transcript line (`Auto -> <model>, <effort>`) and in the receipt (below).

## The decision model: GPU or CPU

Tev1 runs wherever your Ollama runs it.

Gormlin pins two builds of Tev1, each by digest. It does no hardware detection of its own. It asks Ollama where it runs a loaded decision model (Ollama's `/api/ps` reports the model's size and how much of it is in GPU memory):

- **Fully in GPU or Apple-silicon memory:** Auto decides with `jeffrpierce/gormlin-router:4b-q4_k_m`. A decision then takes well under a second (measured 0.14 s median, 0.34 s at the 95th percentile on one test GPU).
- **Anything less (CPU-only):** Auto decides with the smaller `jeffrpierce/gormlin-router:0.8b-q8_0`, and unloads the 4B from Ollama. On one 8-thread desktop CPU the 0.8B measured a median of 1.4 s and a 99th percentile of 4.6 s.
- **Nothing loaded yet:** only when nothing at all is resident in that Ollama does Auto start with the 4B (or with the 0.8B if only the 0.8B is installed) and read where Ollama runs it after the first decision. A CPU-only Ollama then switches to the 0.8B. Another model already resident there (the embedding model usually is) is the evidence: one with GPU memory means Ollama uses a GPU, so the 4B; one without means the CPU only, so the 0.8B.

The Auto row in the chat model menu says which build is active and why (for example "Ollama runs jeffrpierce/gormlin-router:4b-q4_k_m on the GPU (... of its ... are in GPU memory), so Auto decides with jeffrpierce/gormlin-router:4b-q4_k_m."). The log receipt `routing: decision model selected` names the evidence, and `routing: decision model unloaded` records the 4B being unloaded.

<!-- recheck: cpu-decision -->
How long Gormlin waits: the three questions are sent in parallel and must all answer within a bound that depends on the build, taken from its measured latency: **3 seconds** for the 4B on a GPU, **7 seconds** for the 0.8B on the CPU, and **15 seconds** for the very first decision, while it is still unknown whether Ollama runs the 4B on a GPU. When Ollama does not list the model as loaded, Gormlin adds 10 more seconds so the model can load. The timeouts are not a setting.

If Tev1 does not answer in time, the send is refused as `decider_timeout` and the chat says "The decision model did not answer ... within N ms (model loaded: ...)". Send it again, or choose a model yourself. Once loaded, Tev1 stays loaded, so the load allowance is only needed once per Ollama start.

Any one of the three questions failing refuses the send. There is no one-question fallback.

## Seeing why a route was chosen

1. **The transcript line.** Each Auto turn starts with `Auto -> model, effort`.
2. **The log.** Each decision writes one `routing.choice` receipt at INFO level. This is on without any debug setting. It never contains message text.
3. **More detail.** Start Gormlin with `gormlin --debug=routing`, or switch the routing debug module on live, to also log the unrounded probabilities, each request and reply (sizes, timeout, latency), each Auto build, and each cost candidate.

### The `routing.choice` receipt, field by field

What was decided:

| Field | Meaning |
| --- | --- |
| `decision_point` | `route_choice` for a chat message, `dag_task` for a DAG task. |
| `pool`, `pool_id` | `Auto` and `auto` for Auto, or the pool's name and id. |
| `decider`, `decision_model`, `model_digest`, `question_version` | `ollama-systemone`, the model tag, the digest used, and the wording version of the questions (`route-level.v3`). Receipts with different versions should not be compared. |
| `level` | The level decided, 0 to 3. |
| `work_p` | Probability the message asks for work. Below 0.5 forces level 0. |
| `gate` | `work_below_half` if the work gate decided the level, `score` if the four-way score did. |
| `p0` `p1` `p2` `p3` | Probability of each level, three decimals. The largest is the level when `gate=score`. |
| `score`, `confidence` | Tev1's probability-weighted level and its own confidence figure. |
| `rule` | `work_gate_then_argmax`. |
| `effort_judged` | Effort Tev1 judged: low, medium, high or xhigh. |
| `effort_p` | The four effort probabilities, for example `low:0.070,medium:0.370,high:0.400,xhigh:0.160`. |
| `effort_rule` | `tev1_argmax_clamped`. |
| `effort`, `effort_source` | The effort actually requested after rules, and where it came from (`auto` for the judged effort). |

What Tev1 saw and how long it took:

| Field | Meaning |
| --- | --- |
| `state_bytes`, `state_capped`, `state_cut` | Size of what Tev1 read, whether it was cut to fit 1 KB, and how (`whole`, or `head_tail` for start and end). |
| `decision_latency_ms` | Time for the whole decision. |
| `work_latency_ms`, `tier_latency_ms`, `effort_latency_ms` | Time for each of the three requests. |
| `timeout_ms` | The time allowed: 3000 (4B), 7000 (0.8B) or 15000 (first decision, processor unknown), plus 10000 when the model was not loaded. |
| `decision_processor`, `decision_model_why` | Whether Ollama runs the decision model on the `gpu` or `cpu` (or `unknown` before any load), and the sentence the Auto row shows for it. |
| `model_loaded` | Whether Ollama already had Tev1 loaded. |
| `image_count`, `attachment_count`, `continuation` | Attachments in the message, and whether this is a host-driven turn (a child result, job result or wake). |

What was chosen:

| Field | Meaning |
| --- | --- |
| `member`, `vendor_model_id` | The model that runs. |
| `member_index`, `members` | Its position and how many members Auto had. |
| `member_levels` | Each member as `level=model(source)`, for example `0=claude-haiku-5(auto:catalog:model-tiers.v2)`. |
| `level_source` | Where the member's level came from: `pool` for a pool you wrote, `auto:catalog:model-tiers.v2` for Auto. |
| `selection` | How the member was picked: `cache_cost` for the cheapest at or above the level, or a level-order pick; `+nearest_level` and `+image_filter` mean a borrowed level or skipped models without image input. |
| `account_id`, `route_instance_id` | The exact account and route used. |
| `fallback_enabled` | Whether a pool is set to try the next member on failure (never for Auto). |
| `config_revision` | The configuration revision the decision was made against. |

The cost part appears when Auto chose by price:

| Field | Meaning |
| --- | --- |
| `min_level` | The decided level, used as the minimum. |
| `member_level` | The level of the model that ran. |
| `chosen_by` | `cache_cost` for the cheapest priced model; when nothing could be priced, `cache_warm` for a model already warm for this conversation, else `level_member` for the decided level's own model. |
| `candidates` | List of `model:level:warm|cold:cost_usd:window=W/usable=U`. `warm` means that model served this conversation recently enough to still have the conversation cached. `unpriced` stands in for a cost that could not be computed. `window` is that model's window for this conversation and `usable` the part of it Gormlin fills before it compacts. `:dropped=would_force_compaction` marks a candidate left out because the conversation is already bigger than its usable window; `window=unknown` means the window could not be resolved, and the candidate stays in. |
| `dropped_would_force_compaction` | How many candidates were left out for that reason. |
| `warm_cached` | For warm candidates, `model:cached/prefix` tokens: how much of the conversation prefix its cache holds. |
| `prefix_tokens`, `prefix_source` | Size of the conversation so far and where that number came from (the usage log). |
| `new_input_tokens` | Input added since the last request. |
| `expected_output`, `expected_output_source` | Expected reply size, from the last reply in this conversation or the median of your last 20 requests on the account. |
| `ttl` | Cache lifetime assumed for writes. |
| `cost_why` | Only when no candidate was chosen by price: why (`all_candidates_would_force_compaction` when every candidate was left out for its window). |

### Reading a receipt

Look at `gate`, then `work_p`. If `gate=work_below_half`, Tev1 judged it small talk and nothing else mattered. If `gate=score`, compare `p0` to `p3`: the winner is `level`, and a close race (say 0.46 against 0.49) tells you the call could have gone either way. Then `selection` and `candidates` say which model at or above that level was cheapest and whether warm cache decided it. `effort_p` and `effort` explain the effort. `decision_latency_ms` against `timeout_ms` tells you how close the decision came to timing out.

## What each routing WARN means

These are the WARN-level lines the routing code writes. Each carries `receipt=true`, and the field that names the cause is given with it.

- **`routing: decision failed`**: Tev1 could not decide, so the send was refused and the chat shows the cause. The `cause` field is one of: `decider_unreachable` (Ollama not running), `decider_ollama_too_old` (below 0.40.4), `decider_model_absent` (Tev1 not downloaded), `decider_digest_mismatch` (wrong build), `decider_ollama_not_local` (URL is not this machine), `decider_status_unreadable` (Ollama's model list could not be read), `decider_timeout` (no answer in time), `decider_http_status` (Ollama returned an error), `decider_bad_reply` (the reply was unreadable or lacked the expected probabilities), `decider_request_failed` (the request itself failed). The line also carries the latencies and `timeout_ms`.
- **`routing: decision model download failed`**: the Download action did not finish. `cause` says why (for example `ollama_http_<code>`, `no_progress_for_120s`, `pull_ended_without_success`, `pulled_digest_mismatch`). Auto stays off, and Admin > Route pools > Auto offers Download again.
- **`routing: member cannot run`**: the model picked could not run, for example the account is signed out, a credential is unavailable, or the route is in a rate-limit cooldown. `reason` says which. The send fails, naming the member. (This logs at INFO instead of WARN when the cause is not a dependency problem, or a later member can still be tried.)
- **`routing: fallback activated`**: a pool set to "try the next member" moved on after a member could not run. Auto does not do this. It also writes a transcript notice.
- **`routing: pool unusable`** (WARN for DAG tasks, INFO for chat): the send or task was refused before any model was tried, such as a missing pool or an Auto with no member.
- **`routing: vendor preference unreadable`**: your saved vendor order could not be read, so routing is refused with the cause. No default order is substituted.

Related INFO lines worth knowing: `routing: decision model status` (once whenever Tev1's readiness changes, with the Ollama version and digests), `routing: decision model loaded` (the first decision after a load, with the memory Ollama now holds), `routing: auto leaves out model` and `routing: auto level pick` (why a model was excluded or a vendor won a level), `routing: candidate unpriced` (a model dropped from the price comparison), and `routing: candidate would force compaction` (a model dropped because its window is smaller than the conversation).

## Limits

- Auto cannot be named as a DAG task's model (`task_pool_auto_chat_only`). See [Admin integrations](admin-integrations.md#route-pools) for pools and their levels.
- Host-driven turns (child results, job results, wakes) are decided the same way, on their own text.
- Turning on debug logging is covered in [Troubleshooting](troubleshooting.md). Account setup is in [Accounts](accounts.md). Chat effort and the model menu are in [Chat](chat.md).

## Local endpoint changes and refusals

Each routing operation captures the configured Ollama endpoint and configuration
revision once. Its status reads, three questions, processor observations and
control requests stay on that endpoint. Live edits apply to the next operation.
A Download action likewise keeps its original endpoint through the final digest
check; Admin identifies that endpoint while it is running. Only one download
runs at a time, even when the setting changes.

Auto accepts HTTP or HTTPS on localhost or a loopback IP address. It validates
the actual dial address and refuses redirects to a different scheme, host or
port. A refusal is reported as `decider_endpoint_refused`; configure the intended
local Ollama address directly. HTTPS certificate verification remains enabled.
This does not restrict the shared embedding setting to local addresses: a remote
embedding URL remains configurable, but Auto cannot use it for decisions.

`decider_configuration_unreadable` means the configuration could not be read.
No default daemon is contacted after that failure. Decision receipts distinguish
`decision_config_revision` and `decision_endpoint` from the caller's admission
revision. Endpoint diagnostics omit URL user information, path and query.
The account route, payer and model list are captured with the decision settings;
normal provider admission still checks the selected exact member before running.
